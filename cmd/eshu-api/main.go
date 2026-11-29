// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/authread"
	"github.com/eshu-hq/eshu-api/internal/credresolver"
	"github.com/eshu-hq/eshu-api/internal/sessionstore"
)

// apiKeyEnvVar is the only credential input: the shared-key bearer value
// the auth gate compares against. It travels by environment so the key
// never appears in process flags; an unset variable fails closed and
// every /api/* request 401s until the operator sets it.
const apiKeyEnvVar = "ESHU_API_KEY"

// localAuthEnvVar switches the N3 unified credential resolver on.
// Unset or any other value keeps the legacy relay gates byte-for-byte;
// "1" or "true" (case-insensitive) enables local resolution of the
// shared key and safe-method session cookies, with scoped tokens,
// OIDC bearers, and unsafe-method cookies still relaying.
const localAuthEnvVar = "ESHU_LOCAL_AUTH"

// localAuthEnabled reports whether the unified credential front is
// switched on for this process. Default off: today's behavior.
func localAuthEnabled(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv(localAuthEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// server holds the dependencies of the dispatch surface. It answers
// health and readiness itself, gates /api/* behind the shared key, and
// dispatches authenticated calls to the core origin. It carries no
// credential at rest and takes no core handles.

type server struct {
	coreBaseURL string
	apiKey      string
	log         *slog.Logger
}

func newServer(coreBaseURL, apiKey string, log *slog.Logger) *server {
	return &server{coreBaseURL: coreBaseURL, apiKey: apiKey, log: log}
}

// handler returns the production middleware chain over the dispatch
// routes, with the sunset date read from the environment. The request
// log flows through log, so binary output carries the per-request
// structured lines. The N3 credential front rides dark unless
// ESHU_LOCAL_AUTH switches it on. The work-items, dead-letters,
// decisions, input-invalid-facts, poisoned-links, and replay-events
// query lanes read through the reader-role PG store when
// ESHU_API_ADMIN_READ_DSN mounts it; unset keeps the unconfigured
// lane (shared-key calls answer the local 503, never a forward).
func (s *server) handler() (http.Handler, error) {
	srv := api.NewServer(s.coreBaseURL, s.apiKey).WithTelemetry(api.NewTelemetry(s.log))
	// The mounted reader configs load first and the combined pool
	// ceiling validates before any NewStore dial: with both reader
	// pools mounted, admin + auth per-replica ceilings sum through
	// the single census source (adminread.ReaderBudget), so the two
	// separately pooled lanes stay jointly budgeted under the
	// server ceiling. A single mounted pool passes its own value
	// through its own LoadConfigFromEnv check, unchanged.
	var adminCfg *adminread.Config
	if strings.TrimSpace(os.Getenv(adminread.AdminReadDSNEnv)) != "" {
		cfg, err := adminread.LoadConfigFromEnv(os.Getenv)
		if err != nil {
			return nil, err
		}
		adminCfg = &cfg
	}
	// The G1 providers compute lane (satellite eshu-hq/eshu-api#191)
	// reads through its own reader-role PG store when
	// ESHU_API_AUTH_READ_DSN mounts it; unset keeps the unconfigured
	// lane (flag-ON calls answer the local 503, never a forward).
	// The pool is separate from the admin reader pool so anonymous
	// pre-auth traffic can never borrow admin lane connections, and
	// the two stay jointly budgeted under the ceiling below.
	var authCfg *authread.Config
	if strings.TrimSpace(os.Getenv(authread.AuthReadDSNEnv)) != "" {
		cfg, err := authread.LoadConfigFromEnv(os.Getenv)
		if err != nil {
			return nil, err
		}
		authCfg = &cfg
	}
	if adminCfg != nil && authCfg != nil {
		combined := int(adminCfg.MaxConns + authCfg.MaxConns)
		if err := adminread.ReaderBudget(combined).Validate(); err != nil {
			return nil, fmt.Errorf("eshu-api: combined reader budget (admin %d + auth %d per replica): %w",
				adminCfg.MaxConns, authCfg.MaxConns, err)
		}
	}
	// deltaActive stays a nil interface (never a typed-nil store) when
	// no admin reader is mounted, so the delta-union lane sees the gap.
	var deltaActive apilibadmin.DeltaUnionActiveSource
	adminMaxConns := 0
	if adminCfg != nil {
		openCtx, cancel := context.WithTimeout(context.Background(), adminReadOpenTimeout)
		defer cancel()
		store, err := adminread.NewStore(openCtx, *adminCfg)
		if err != nil {
			return nil, err
		}
		srv.WithWorkItemStore(store).WithDeadLetterStore(store).WithDecisionStore(store).WithInputInvalidStore(store).WithPoisonedLinksStore(store).WithReplayEventStore(store).WithReindexProgress(store)
		deltaActive, adminMaxConns = store, int(adminCfg.MaxConns)
	}
	if authCfg != nil {
		openCtx, cancel := context.WithTimeout(context.Background(), adminReadOpenTimeout)
		defer cancel()
		authStore, err := authread.NewStore(openCtx, *authCfg)
		if err != nil {
			return nil, err
		}
		srv.WithAuthProviderStore(authStore)
	}
	if err := applyAuthCompute(srv, os.Getenv); err != nil {
		return nil, err
	}
	// The delta-union lane (#169 R2b) rides dark behind its own flag
	// and composes the admin reader above with the graph runner.
	if err := applyDeltaUnionCompute(srv, os.Getenv, deltaActive, adminMaxConns, s.log); err != nil {
		return nil, err
	}
	// The admin mutation lanes (#497 S3) ride dark behind one flag per
	// operation. coreserve v0.1.0 exports no constructor for core's
	// shared auth context, so AuthContext stays nil until the library
	// consume lands: a flag set on this build answers the local 503.
	if err := applyAdminMutationLanes(srv, os.Getenv, adminMutationWirers, adminMutationBootDeps{}, s.log); err != nil {
		return nil, err
	}
	if localAuthEnabled(os.Getenv) {
		// The session store is genuinely absent in this lane: no
		// session-pool construction has landed yet, so no
		// *sessionstore.Store can be constructed. Pass a nil
		// interface, never a typed-nil store, so cookie traffic
		// takes the nil-store relay split. The later store wiring
		// loads the secret-mapped ESHU_SESSION_DSN via
		// sessionstore.LoadCredentialFromEnv (RoleSessionRW) and
		// passes the live store here. (Unrelated: the work-items
		// reader pool above is a different store on its own DSN.)
		var sessions sessionstore.Resolver
		res := credresolver.New(s.apiKey, sessions)
		res.Enabled = true
		srv.WithCredentialResolver(res)
	}
	return srv.Handler(api.V0SunsetFromEnv(os.Getenv)), nil
}

// applyAuthCompute reads the SINGLE G1-G7 compute flag once at boot
// and wires it onto srv: default OFF keeps every leaf on its legacy
// core-fetch path; ON serves the wired compute lanes (providers,
// sign-in-policy, and setup-state today, more leaves to come). The
// flag-ON setup-state lane echoes the deployment bootstrap mode
// instead of the core fetch (see api/setupstate_compute.go), so the
// mode loads here, and only here: an invalid value refuses the boot
// while the lane is live and changes nothing while it stays dark.
// It is the same variable the core seeding reads.
func applyAuthCompute(srv *api.Server, getenv func(string) string) error {
	authCompute := api.AuthComputeEnabled(getenv)
	srv.WithAuthCompute(authCompute)
	if !authCompute {
		return nil
	}
	mode, err := api.BootstrapModeFromEnv(getenv)
	if err != nil {
		return err
	}
	srv.WithBootstrapMode(mode)
	return nil
}

// adminReadOpenTimeout bounds reader-pool establishment at boot: a
// hanging database fails the boot fast instead of stalling it.
const adminReadOpenTimeout = 30 * time.Second

func run(args []string, logOut *slog.Logger) error {
	flags := flag.NewFlagSet("eshu-api", flag.ContinueOnError)
	addr := flags.String("addr", ":8080", "listen address for the dispatch surface")
	coreBaseURL := flags.String("core-base-url", "", "core read-API origin, for example https://core:8443")
	if err := flags.Parse(args); err != nil {
		return err
	}
	// The key travels by environment only, never by flag, so it stays out
	// of the process table. Empty fails closed at the auth gate.
	key := os.Getenv(apiKeyEnvVar)
	if *coreBaseURL == "" {
		return fmt.Errorf("eshu-api: --core-base-url is required")
	}
	srv := newServer(*coreBaseURL, key, logOut)
	h, err := srv.handler()
	if err != nil {
		return err
	}
	logOut.Info("eshu-api serving",
		"core_read_contracts", api.CoreReadContractsVersion,
		"admission_contracts", api.SuppressionAdmissionContractVersion,
		"addr", *addr,
	)
	return buildServer(*addr, h).ListenAndServe()
}

// Server timeouts. ReadHeaderTimeout stays the first bound a slow
// client meets; ReadTimeout then bounds the full request read so a
// dripping body cannot hold a connection indefinitely. WriteTimeout
// clears the 30 s relay bound (api.dispatchTimeout) with room for the
// body copy, so it never cuts a relay that is still within its own
// budget — it only bounds a genuinely stuck write. IdleTimeout
// recycles idle keep-alive connections.
const (
	serverReadHeaderTimeout = 5 * time.Second
	serverReadTimeout       = 10 * time.Second
	serverWriteTimeout      = 45 * time.Second
	serverIdleTimeout       = 60 * time.Second
)

// buildServer assembles the production HTTP server: the dispatch
// chain with every connection bound set, so no slow client can hold
// a worker indefinitely.
func buildServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		WriteTimeout:      serverWriteTimeout,
		IdleTimeout:       serverIdleTimeout,
	}
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(os.Args[1:], logger); err != nil {
		logger.Error("eshu-api exited", "error", err)
		os.Exit(1)
	}
}
