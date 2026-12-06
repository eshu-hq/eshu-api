// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/idpegress"
)

// Shared auth library mux builder (eshu-hq/eshu-api#557, first L1 commit
// of auth-G3). Every auth wave (G2..G7) serves its routes from its own
// coreserve NewCoreServeMux, one per privilege class, with no fork of the
// library (ADR-0002 N1):
//
//   - The auth chain is shared and built once per boot
//     (buildAuthLibraryChain): the scoped-token resolver chain and the
//     browser-session resolver over the session pool, and the counted
//     governance audit appender over the audit pool. Resolvers and the
//     chain appender are CoreServeDeps fields, separate from the wiring
//     database, so every wave's mux judges credentials the same way.
//   - The handlers come from a BuildAuthWiring over the wave's own class
//     pool (buildAuthLibraryMux): the session pool for G2, the admin_read
//     pool for G3.
//   - Pool telemetry accumulates per pool (registerAuthPoolTelemetry):
//     each wave registers the gauges and connect-failure rows for the
//     pools it adds, and the one connect observer covers all of them.
//
// A wave file (auth_g<N>_boot.go) owns only its pool preconditions, its
// unmounted WARN, and its pool labels.

// scopedTokensFileEnv is the core variable that points BuildScopedTokenAuth
// at a scoped-token registry file, the second enforcement source besides
// the shared key (core: internal/scopedtoken/env.go FileEnvVar).
const scopedTokensFileEnv = "ESHU_SCOPED_TOKENS_FILE"

// authLibraryBuildTimeout bounds the scoped-token chain build. It reads a
// registry file at most (OIDC bearer discovery runs lazily on first
// token verification through authBearerNewHTTPClient), so the bound only
// guards a hung filesystem.
const authLibraryBuildTimeout = 30 * time.Second

// authBearerNewHTTPClient builds the guarded HTTP client handed to
// coreserve.BuildScopedTokenAuth (ScopedTokenDeps.HTTPClient, eshu#11945)
// for OIDC bearer discovery and JWKS fetches. Tests override it in
// _test.go only for local httptest fixtures or fail-closed nil checks,
// never behind an environment variable, so the shipped binary always
// builds the strict idpegress client.
var authBearerNewHTTPClient = idpegress.NewBearerClient

// authLibraryInputs carries what the wave builders need besides the
// library holder.
type authLibraryInputs struct {
	getenv        func(string) string
	apiKey        string
	unifiedAuth   bool
	cookieSecure  coreserve.CookieSecureMode
	bootstrapMode string
	pools         *authwrite.Pools
	log           *slog.Logger
}

// authLibraryChain is the auth chain every library mux shares.
type authLibraryChain struct {
	// scoped is the scoped-token resolver chain over the session pool.
	scoped coreserve.ScopedTokenAuth
	// sessions resolves browser-session cookies over the session pool.
	sessions coreserve.BrowserSessionResolver
	// audit is the counted appender over the audit pool. It is the only
	// appender any mux's CoreServeDeps.GovernanceAudit receives.
	audit coreserve.GovernanceAuditAppender
}

// buildAuthLibraryChain builds the shared auth chain over the session pool
// and the audit-pool store auditStore. It returns a nil chain and no error
// when the chain has no enforcement source (an empty shared key and no
// scoped-token file): a mux on that chain would open dev-mode reads (core:
// internal/query/auth.go:178), while the flag-off gates fail closed on the
// empty key. The caller then leaves its wave unmounted.
func buildAuthLibraryChain(lib *libraryAuth, in authLibraryInputs, session *sql.DB, auditStore coreserve.GovernanceAuditSummaryReader) (*authLibraryChain, error) {
	tel := lib.telemetry
	appender := coreserve.NewGovernanceAuditAppender(auditStore)
	if auditStore == nil || appender == nil {
		return nil, fmt.Errorf("eshu-api: %s on: the governance audit store has no append surface", api.AuthComputeEnvVar)
	}
	counted, err := newCountingAuditAppender(appender, tel.providers.MeterProvider(), in.log)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: audit counter: %w", api.AuthComputeEnvVar, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), authLibraryBuildTimeout)
	defer cancel()
	scoped, err := coreserve.BuildScopedTokenAuth(ctx, coreserve.ScopedTokenDeps{
		Getenv:      in.getenv,
		DB:          session,
		Instruments: tel.instruments,
		Logger:      in.log,
		APIKey:      in.apiKey,
		HTTPClient:  authBearerNewHTTPClient(),
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: auth-G2 scoped-token chain: %w", api.AuthComputeEnvVar, err)
	}
	if !scoped.EnforcementConfigured {
		return nil, nil
	}
	return &authLibraryChain{
		scoped:   scoped,
		sessions: coreserve.NewBrowserSessionResolver(session, tel.instruments),
		audit:    counted,
	}, nil
}

// authMuxClass is one wave's privilege class: the pool its handlers read
// and the governance audit store its wiring reads summaries from.
type authMuxClass struct {
	// wave names the wave in error text ("auth-G2").
	wave string
	// db is the class pool BuildAuthWiring builds the handlers over.
	db *sql.DB
	// audit is the wiring's GovernanceAudit store. Only the mux's chain
	// appends through the counted appender; the wiring handlers append
	// through this raw store, uncounted, and none of the mounted reads
	// appends.
	audit coreserve.GovernanceAuditSummaryReader
	// probeClient is the guarded HTTP client the wiring hands to the
	// provider-config connection tester (coreserve
	// AuthWiringDeps.ProbeHTTPClient). Only auth-G6d sets it; a nil
	// client disables test-connection/enable with the existing audited
	// 503 and never falls back to http.DefaultClient.
	probeClient *http.Client
	// loginClient is the guarded HTTP client the wiring hands to the
	// OIDC and GitHub login connectors (coreserve
	// AuthWiringDeps.LoginHTTPClient). Only auth-G7b sets it; every other
	// wave passes nil, so its wiring builds no login handler (the login
	// routes on that mux stay the library's own 503) and never falls
	// back to http.DefaultClient.
	loginClient *http.Client
}

// buildAuthLibraryMux builds one wave's NewCoreServeMux: the handlers from
// a BuildAuthWiring over class.db, the auth chain from chain. DB, Graph,
// and Getenv stay nil: only the auth chain and the wave's handlers ever
// see a request, and every other handler in the mux stays fail-closed.
func buildAuthLibraryMux(lib *libraryAuth, in authLibraryInputs, chain *authLibraryChain, class authMuxClass) (http.Handler, *coreserve.CoreAuthWiring, error) {
	tel := lib.telemetry
	wiring, err := coreserve.BuildAuthWiring(coreserve.AuthWiringDeps{
		Getenv:          in.getenv,
		DB:              class.db,
		Instruments:     tel.instruments,
		CookieSecure:    in.cookieSecure,
		BootstrapMode:   in.bootstrapMode,
		GovernanceAudit: class.audit,
		Logger:          in.log,
		ProbeHTTPClient: class.probeClient,
		LoginHTTPClient: class.loginClient,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("eshu-api: %s on: %s library wiring: %w", api.AuthComputeEnvVar, class.wave, err)
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Getenv:                    nil,
		APIKey:                    in.apiKey,
		ScopedTokenResolver:       chain.scoped.Resolver,
		BrowserSessionResolver:    chain.sessions,
		AuthEnforcementConfigured: chain.scoped.EnforcementConfigured,
		Governance:                lib.governance,
		GovernanceAudit:           chain.audit,
		CookieSecure:              in.cookieSecure,
		BootstrapMode:             in.bootstrapMode,
		Instruments:               tel.instruments,
		Logger:                    in.log,
		Auth:                      wiring,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("eshu-api: %s on: %s library mux: %w", api.AuthComputeEnvVar, class.wave, err)
	}
	return mux, wiring, nil
}

// registerAuthPoolTelemetry registers the eshu_api_db_pool_* gauges and the
// connect-failure counter (eshu-hq/eshu-api#523) for each pool in labels,
// with a zero row for every connect reason, and points the pools' single
// connect observer at every counter registered so far. A pool already
// registered is skipped, so waves that share a pool never register it
// twice. It binds late: the pools opened before the providers existed,
// and they never dial before first use, so no failure precedes it.
func registerAuthPoolTelemetry(lib *libraryAuth, pools *authwrite.Pools, labels map[authwrite.Pool]string) error {
	providers := lib.telemetry.providers
	if lib.connectCounters == nil {
		lib.connectCounters = make(map[authwrite.Pool]func(string), len(labels))
	}
	// The closed pool order (session, audit, admin_read, session_write,
	// identity_login, identity_write, admin_write, provider_write,
	// provider_read, provider_probe, saml_login, oauth_login), not map
	// order.
	order := slices.DeleteFunc(authwrite.All(), func(p authwrite.Pool) bool { _, ok := labels[p]; return !ok })
	for _, pool := range order {
		if _, done := lib.connectCounters[pool]; done {
			continue
		}
		db, ok := pools.DB(pool)
		if !ok {
			return fmt.Errorf("auth library pool %s is not open", pool)
		}
		if err := providers.RegisterDBStats(labels[pool], db); err != nil {
			return err
		}
	}
	reasons := authwrite.ConnectReasons()
	for _, pool := range order {
		if _, done := lib.connectCounters[pool]; done {
			continue
		}
		fn, err := providers.RegisterConnectFailures(labels[pool], reasons)
		if err != nil {
			return err
		}
		lib.connectCounters[pool] = fn
	}
	count := maps.Clone(lib.connectCounters)
	pools.SetConnectObserver(func(pool authwrite.Pool, reason string) {
		if fn, ok := count[pool]; ok {
			fn(reason)
		}
	})
	return nil
}

// noEnforcementReason is the WARN wording for a boot with no auth
// enforcement source.
const noEnforcementReason = "the library has no auth enforcement source (an empty shared key and no scoped-token file)"

// noEnforcementSource reports, from the environment alone, that neither
// the shared key nor a scoped-token registry file is set. It stands in
// for the chain's EnforcementConfigured on the path that has no pools to
// build the chain over; the OIDC bearer source cannot count, because the
// boot refuses ESHU_AUTH_RESOURCE_URI whenever both G2 pools are set.
func noEnforcementSource(in authLibraryInputs) bool {
	if in.unifiedAuth && strings.TrimSpace(in.getenv(oidcBearerAudienceEnv)) != "" {
		return false
	}
	return in.apiKey == "" && strings.TrimSpace(in.getenv(scopedTokensFileEnv)) == ""
}
