// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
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
	// openAdminRead opens the admin reader pool (adminread.NewStore).
	// It is a field so the boot-unwind test can register a fake pool
	// without a live database.
	openAdminRead func(context.Context, adminread.Config) (*adminread.Store, error)
	// buildAsk builds core's Ask wiring (coreserve.BuildAsk). Overridden
	// in boot tests to count single construction across status and ask.
	buildAsk func(coreserve.AskDeps) coreserve.AskResult
}

func newServer(coreBaseURL, apiKey string, log *slog.Logger) *server {
	return &server{
		coreBaseURL:   coreBaseURL,
		apiKey:        apiKey,
		log:           log,
		openAdminRead: adminread.NewStore,
		buildAsk:      coreserve.BuildAsk,
	}
}

func (s *server) askBuilder() func(coreserve.AskDeps) coreserve.AskResult {
	if s.buildAsk != nil {
		return s.buildAsk
	}
	return coreserve.BuildAsk
}

// applyAuthCompute reads the SINGLE G1-G7 compute flag once at boot
// and wires it onto srv: default OFF keeps every leaf on its legacy
// core-fetch path; ON serves the wired compute lanes (providers,
// sign-in-policy, and setup-state today, more leaves to come). The
// flag-ON setup-state lane echoes the deployment bootstrap mode
// instead of the core fetch (see api/setupstate_compute.go), so the
// mode loads here, and only here: an invalid value refuses the boot
// while the lane is live and changes nothing while it stays dark.
// It is the same variable the core seeding reads. Flag ON also builds
// the coreserve v0.3.0 library auth wiring (issue #508, see
// buildLibraryAuthWith) and returns it for the boot to hold. Flag ON also
// appends the library's OTEL registry to GET /metrics. Flag OFF returns
// before reading any library or OTEL input and holds nothing. This form
// has no auth library pools, so no G2 route mounts; the boot calls
// applyAuthComputeWith (cmd/eshu-api/auth_g2_boot.go) with the pools it
// opened.
func applyAuthCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) (*libraryAuth, error) {
	return applyAuthComputeWith(srv, getenv, apiKey, nil, log)
}

// adminReadOpenTimeout bounds reader-pool establishment at boot: a
// hanging database fails the boot fast instead of stalling it.
const adminReadOpenTimeout = 30 * time.Second

func run(args []string, logOut *slog.Logger) error {
	return runWith(args, logOut, net.Listen)
}

// runWith is run with the listener constructor as a seam, so the
// real-signal test can serve on a listener it already holds.
func runWith(args []string, logOut *slog.Logger, listen func(network, address string) (net.Listener, error)) error {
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
	// The drain plan loads before any pool opens, so a bad value
	// refuses the boot without a pool to unwind.
	drainCfg, err := loadDrainConfig(os.Getenv)
	if err != nil {
		return err
	}
	b, err := newServer(*coreBaseURL, key, logOut).build()
	if err != nil {
		return err
	}
	logOut.Info("eshu-api serving",
		"core_read_contracts", api.CoreReadContractsVersion,
		"admission_contracts", api.SuppressionAdmissionContractVersion,
		"addr", *addr,
	)
	ln, err := listen("tcp", *addr)
	if err != nil {
		closePools(b.closers(), drainCfg.poolClose, logOut)
		return err
	}
	return newDrainer(*addr, b.handler, b.api, b.closers(), drainCfg, logOut).serveSignals(ln)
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
