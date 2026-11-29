// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Auth-G2 L1 boot (eshu-hq/eshu-api#514, arbiter ruling on epic #69):
// with the compute flag on and BOTH auth library pools configured, the
// boot builds exactly one coreserve NewCoreServeMux and hands it to the
// G2 seam (api/auth_g2_wave.go), which serves it for the three
// session/self reads and their trailing-slash twins only.
//
//   - The mux gets DB, Graph, and Getenv nil, so every non-auth handler
//     it holds stays fail-closed. Its auth chain judges every credential
//     class: the shared key, scoped tokens resolved over the session
//     pool (BuildScopedTokenAuth), and browser sessions resolved over the
//     session pool (NewBrowserSessionResolver).
//   - The auth-family handlers come from a BuildAuthWiring over the
//     session pool; the governance audit store and its appender sit on
//     the audit pool, behind the counting decorator
//     (countingAuditAppender), because the library discards append
//     errors.
//   - A pool absent leaves the mux unbuilt and the G2 routes answer the
//     G1 local 503: never a nil-database library, which would 401 valid
//     cookies. With the flag on, either or both DSNs unset logs one WARN
//     at boot naming every absent variable: on an image at or past this
//     change the three routes that relay today turn into 503s.
//   - No enforcement source (an empty ESHU_API_KEY and no scoped-token
//     file) also leaves the mux unbuilt, with one WARN naming
//     ESHU_API_KEY: the library would open dev-mode reads where the
//     flag-off D8 gate fails closed. When a DSN is also absent, that
//     same single WARN names ESHU_API_KEY next to the DSN variables.
//   - OIDC bearer resolution stays dark after G2: ESHU_AUTH_RESOURCE_URI
//     set together with both pools refuses the boot instead of letting
//     the library start judging OIDC bearers.
//
// Shutdown: the mux holds no closer of its own. The drain closes the
// OTEL providers first and then the auth library pools, after the last
// handler returned ((*boot).closers).

// oidcBearerAudienceEnv is the core variable that switches the OIDC
// bearer resolver on inside BuildScopedTokenAuth.
const oidcBearerAudienceEnv = "ESHU_AUTH_RESOURCE_URI"

// scopedTokensFileEnv is the core variable that points BuildScopedTokenAuth
// at a scoped-token registry file, the second enforcement source besides
// the shared key (core: internal/scopedtoken/env.go FileEnvVar).
const scopedTokensFileEnv = "ESHU_SCOPED_TOKENS_FILE"

// Pool labels on the eshu_api_db_pool_* gauges (closed set, code
// constants).
const (
	authG2SessionPoolLabel = "auth_library_session"
	authG2AuditPoolLabel   = "auth_library_audit"
)

// authG2BuildTimeout bounds the scoped-token chain build. It reads a
// registry file at most (the OIDC bearer resolver, the only builder that
// could dial, stays off), so the bound only guards a hung filesystem.
const authG2BuildTimeout = 30 * time.Second

// authG2Inputs carries what buildAuthG2 needs besides the library holder.
type authG2Inputs struct {
	getenv        func(string) string
	apiKey        string
	cookieSecure  coreserve.CookieSecureMode
	bootstrapMode string
	pools         *authwrite.Pools
	log           *slog.Logger
}

// applyAuthComputeWith is applyAuthCompute with the auth library pools
// the boot opened (nil when none). With the flag on and both pools set
// it also attaches the G2 library mux to srv.
func applyAuthComputeWith(srv *api.Server, getenv func(string) string, apiKey string, pools *authwrite.Pools, log *slog.Logger) (*libraryAuth, error) {
	authCompute := api.AuthComputeEnabled(getenv)
	srv.WithAuthCompute(authCompute)
	if !authCompute {
		return nil, nil
	}
	mode, err := api.BootstrapModeFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	srv.WithBootstrapMode(mode)
	lib, err := buildLibraryAuthWith(getenv, mode, apiKey, pools, log)
	if err != nil {
		return nil, err
	}
	// The flag-ON OTEL registry (issue #513) follows the hand-rolled
	// series on GET /metrics; flag off sets no appender, so the bytes
	// stay the base golden.
	srv.WithMetricsAppender(lib.telemetry.writeMetrics)
	if lib.g2 != nil {
		srv.WithAuthG2Library(lib.g2)
	}
	return lib, nil
}

// buildAuthG2 builds the G2 library mux onto lib when both pools are
// configured, and leaves lib.g2 nil otherwise. On error the caller shuts
// the telemetry down.
func buildAuthG2(lib *libraryAuth, in authG2Inputs) error {
	session, haveSession := in.pools.DB(authwrite.Session)
	audit, haveAudit := in.pools.DB(authwrite.Audit)
	if !haveSession || !haveAudit {
		var absent []string
		if !haveSession {
			absent = append(absent, authwrite.SessionDSNEnv)
		}
		if !haveAudit {
			absent = append(absent, authwrite.AuditDSNEnv)
		}
		reason := "both auth library DSNs are required"
		// Name the second cause in the same single WARN: the chain below
		// never runs without pools, so an operator who only fixed the DSNs
		// would meet a second unmounted boot for the empty key.
		if noEnforcementSource(in) {
			absent = append(absent, apiKeyEnvVar)
			reason += " and " + noEnforcementReason
		}
		warnAuthG2Unmounted(in.log, reason, absent)
		return nil
	}
	if strings.TrimSpace(in.getenv(oidcBearerAudienceEnv)) != "" {
		return fmt.Errorf("eshu-api: %s on: %s cannot be set while %s and %s are set: OIDC bearer resolution stays dark until its own wave; unset it",
			api.AuthComputeEnvVar, oidcBearerAudienceEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv)
	}
	tel := lib.telemetry
	store := coreserve.NewGovernanceAuditStore(audit, tel.instruments, in.log)
	appender := coreserve.NewGovernanceAuditAppender(store)
	if store == nil || appender == nil {
		return fmt.Errorf("eshu-api: %s on: the governance audit store has no append surface", api.AuthComputeEnvVar)
	}
	counted, err := newCountingAuditAppender(appender, tel.providers.MeterProvider(), in.log)
	if err != nil {
		return fmt.Errorf("eshu-api: %s on: audit counter: %w", api.AuthComputeEnvVar, err)
	}
	// Only the mux's GovernanceAudit goes through the counted appender.
	// The other wiring handlers (LocalIdentity, Setup, OIDC, SAML) append
	// through this raw store, uncounted; none of them is mounted in L1.
	wiring, err := coreserve.BuildAuthWiring(coreserve.AuthWiringDeps{
		Getenv:          in.getenv,
		DB:              session,
		Instruments:     tel.instruments,
		CookieSecure:    in.cookieSecure,
		BootstrapMode:   in.bootstrapMode,
		GovernanceAudit: store,
		Logger:          in.log,
	})
	if err != nil {
		return fmt.Errorf("eshu-api: %s on: auth-G2 library wiring: %w", api.AuthComputeEnvVar, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), authG2BuildTimeout)
	defer cancel()
	scoped, err := coreserve.BuildScopedTokenAuth(ctx, coreserve.ScopedTokenDeps{
		Getenv:      in.getenv,
		DB:          session,
		Instruments: tel.instruments,
		Logger:      in.log,
		APIKey:      in.apiKey,
	})
	if err != nil {
		return fmt.Errorf("eshu-api: %s on: auth-G2 scoped-token chain: %w", api.AuthComputeEnvVar, err)
	}
	// The guard sits at the mux build, which later waves reuse: with no
	// enforcement source (an empty shared key and no scoped-token file)
	// the library opens dev-mode reads (core: internal/query/auth.go:178),
	// while the flag-off D8 gate fails closed on the empty key. Never
	// widen access on the flip: leave G2 unmounted.
	if !scoped.EnforcementConfigured {
		warnAuthG2Unmounted(in.log, noEnforcementReason, []string{apiKeyEnvVar})
		return nil
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		// DB, Graph, and Getenv stay nil: only the auth chain and the
		// three G2 handlers ever see a request, and every other handler
		// in this mux stays fail-closed.
		DB:                        nil,
		Graph:                     nil,
		Getenv:                    nil,
		APIKey:                    in.apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		BrowserSessionResolver:    coreserve.NewBrowserSessionResolver(session, tel.instruments),
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                lib.governance,
		GovernanceAudit:           counted,
		CookieSecure:              in.cookieSecure,
		BootstrapMode:             in.bootstrapMode,
		Instruments:               tel.instruments,
		Logger:                    in.log,
		Auth:                      wiring,
	})
	if err != nil {
		return fmt.Errorf("eshu-api: %s on: auth-G2 library mux: %w", api.AuthComputeEnvVar, err)
	}
	if err := tel.providers.RegisterDBStats(authG2SessionPoolLabel, session); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	if err := tel.providers.RegisterDBStats(authG2AuditPoolLabel, audit); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	if err := observeAuthG2ConnectFailures(tel.providers, in.pools); err != nil {
		return fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	lib.wiring = wiring
	lib.g2 = mux
	return nil
}

// observeAuthG2ConnectFailures registers the connect-failure counter
// (eshu-hq/eshu-api#523) for both auth library pools, under the same pool
// labels as the gauges and with a zero row for every connect reason,
// then points the pools' observer at it. It binds late: the pools opened
// before the providers existed, and they never dial before first use, so
// no failure precedes it. 2 pools x 9 reasons = 18 fixed series.
func observeAuthG2ConnectFailures(providers *otelsdk.Providers, pools *authwrite.Pools) error {
	reasons := authwrite.ConnectReasons()
	count := make(map[authwrite.Pool]func(string), 2)
	for pool, label := range map[authwrite.Pool]string{
		authwrite.Session: authG2SessionPoolLabel,
		authwrite.Audit:   authG2AuditPoolLabel,
	} {
		fn, err := providers.RegisterConnectFailures(label, reasons)
		if err != nil {
			return err
		}
		count[pool] = fn
	}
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
// boot refuses ESHU_AUTH_RESOURCE_URI whenever both pools are set.
func noEnforcementSource(in authG2Inputs) bool {
	return in.apiKey == "" && strings.TrimSpace(in.getenv(scopedTokensFileEnv)) == ""
}

// warnAuthG2Unmounted logs the one boot-time WARN for a flag-ON boot that
// leaves G2 unmounted. The flag is shared with G1, so this fires once at
// boot and never per request: the serving lane answers the local 503
// silently (api/auth_g2_wave.go). absent names variables, never values.
func warnAuthG2Unmounted(log *slog.Logger, reason string, absent []string) {
	log.Warn("auth-G2 routes are not mounted: "+reason+
		"; GET "+strings.Join(authG2RoutePaths, ", GET ")+" answer the local 503",
		"flag", api.AuthComputeEnvVar, "absent", strings.Join(absent, ","))
}

// authG2RoutePaths are the three G2 reads the unmounted WARN names.
var authG2RoutePaths = []string{"/api/v0/auth/browser-session", "/api/v0/auth/sessions", "/api/v0/auth/profile"}
