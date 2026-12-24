// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/auth"
	"github.com/eshu-hq/eshu-api/internal/authhttp"
)

// libraryAuth is the pinned coreserve auth wiring the flag-ON boot
// builds (issue #508). With the cohesive auth writer and audit pools
// configured (issue #514, auth-G2 L1; #889) it also carries the one
// library mux the G2 seam
// serves; otherwise no route mounts it and the wiring only proves at
// boot that the deployment's auth configuration is one the library
// accepts, the same startup check core-api runs.
type libraryAuth struct {
	// wiring is the auth-family handler set from BuildAuthWiring: over
	// the cohesive auth writer pool when g2 is mounted, over a nil
	// database
	// otherwise (every DB-backed route it holds would fail closed).
	wiring *authhttp.CoreAuthWiring
	// governance is the hosted-governance posture for
	// AuthMiddlewareDeps.Governance, loaded the way core-api loads it. It
	// must never be left zero: the zero value admits all-scope bearers.
	governance authhttp.GovernanceStatusConfig
	// cookieSecure and bootstrapMode capture the validated auth wiring settings
	// so every unified-auth compute lane reuses the identical values.
	cookieSecure  authhttp.CookieSecureMode
	bootstrapMode string
	// telemetry is the OTEL providers and the Instruments the wiring
	// was built with (issue #513). The drain shuts it down first.
	telemetry *telemetry
	// g2 is the NewCoreServeMux behind the G2 seam (issue #514), or nil
	// when a cohesive pool is absent: the G2 routes then answer the G1
	// local 503.
	g2 http.Handler
	// g3 is the NewCoreServeMux over the cohesive auth writer pool
	// behind the G3 seam (issue #557), or nil when that pool, a G2 pool,
	// or an
	// enforcement source is absent: the nine G3 reads then answer the G1
	// local 503.
	g3 http.Handler
	// g4 is the NewCoreServeMux over the cohesive auth writer pool
	// behind the G4 seam (issue #569), or nil when that pool, a G2 pool,
	// or an enforcement source is absent: the seven G4 session and token
	// lifecycle routes then answer the G1 local 503.
	g4 http.Handler
	// g5a and g5b are the NewCoreServeMux over the cohesive auth writer
	// pool behind the G5 seam (G5 ruling section 10), or
	// nil when unbuilt: the G5 routes then answer the G1 local 503.
	// buildAuthG5a and buildAuthG5b (auth_g5a_boot.go, auth_g5b_boot.go)
	// build nothing until the G5 L1 leaves land.
	g5a http.Handler
	g5b http.Handler
	// g6a..g6d are the NewCoreServeMux over the cohesive auth writer
	// pool behind the G6 seam, and g7a and g7b the muxes over
	// the cohesive auth writer pool behind the G7 seam (G6/G7 ruling
	// section 9), or nil when
	// unbuilt: those routes then answer the G1 local 503. Each class's
	// build step (auth_g6a_boot.go .. auth_g7b_boot.go) builds nothing
	// until its L1 leaf lands.
	g6a http.Handler
	g6b http.Handler
	g6c http.Handler
	g6d http.Handler
	g7a http.Handler
	g7b http.Handler
	// g6dGuard is the egress-guard state the boot line reports
	// (auth_g6d_egress_guard): "strict" when the G6d mux mounts with the
	// idpegress probe client, or the unmounted reason otherwise.
	g6dGuard string
	// g7bGuard is the egress-guard state the boot line reports
	// (auth_g7b_egress_guard): "strict" when the G7b mux mounts with the
	// idpegress login client, or the unmounted reason otherwise.
	g7bGuard string
	// chain is the auth chain every wave's mux shares (auth_mux_build.go),
	// or nil when G2 left it unbuilt.
	chain *authLibraryChain
}

// applyAuthComputeWith is applyAuthCompute with the cohesive pools
// the boot opened (nil when none). With the flag on it attaches every
// wave library mux the boot built to srv.
func applyAuthComputeWith(srv *api.Server, getenv func(string) string, apiKey string, pools *authPools, log *slog.Logger) (*libraryAuth, error) {
	return applyAuthComputeWithTel(srv, getenv, apiKey, pools, nil, log)
}

// applyAuthComputeWithTel is applyAuthComputeWith with the boot's
// shared telemetry: when the cohesive pools opened (#889) the
// library wiring rides their providers even when no auth writer
// pool is configured, so the pg_* pool gauges keep reaching
// GET /metrics instead of being shadowed by a second providers set.
func applyAuthComputeWithTel(srv *api.Server, getenv func(string) string, apiKey string, pools *authPools, sharedTel *telemetry, log *slog.Logger) (*libraryAuth, error) {
	// The providers lane resolves an empty tenant_id against the
	// same ESHU_DEFAULT_TENANT_ID core reads (#12774); blank keeps
	// "default".
	srv.WithAuthDefaultTenantID(getenv(api.AuthDefaultTenantEnvVar))
	unified := api.UnifiedAuthEnabled(getenv)
	srv.WithUnifiedAuth(unified)
	mode, err := api.BootstrapModeFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	srv.WithBootstrapMode(mode)
	// The setup-state claim_mode echo (#12776) reads the same
	// ESHU_SETUP_TOKEN[_FILE] the library wiring verifies claims with,
	// and refuses the boot on an invalid token as core does.
	setupToken, err := api.SetupTokenConfiguredFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	srv.WithSetupTokenConfigured(setupToken)
	lib, err := buildLibraryAuthWith(getenv, mode, apiKey, pools, sharedTel, log)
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
	if lib.g3 != nil {
		srv.WithAuthG3Library(lib.g3)
	}
	if lib.g4 != nil {
		srv.WithAuthG4Library(lib.g4)
	}
	if lib.g5a != nil {
		srv.WithAuthG5aLibrary(lib.g5a)
	}
	if lib.g5b != nil {
		srv.WithAuthG5bLibrary(lib.g5b)
	}
	for _, attach := range []struct {
		mux  http.Handler
		with func(http.Handler) *api.Server
	}{
		{lib.g6a, srv.WithAuthG6aLibrary},
		{lib.g6b, srv.WithAuthG6bLibrary},
		{lib.g6c, srv.WithAuthG6cLibrary},
		{lib.g6d, srv.WithAuthG6dLibrary},
		{lib.g7a, srv.WithAuthG7aLibrary},
		{lib.g7b, srv.WithAuthG7bLibrary},
	} {
		if attach.mux != nil {
			attach.with(attach.mux)
		}
	}
	return lib, nil
}

// buildLibraryAuthWith builds the library auth wiring for the flag-ON
// boot, in core-api's order: cookie-secure mode, then BuildAuthWiring,
// then the governance posture. It passes the real environment through
// unfiltered: under coreserve v0.9.20 (since #12273), an unset provider-config
// DEK (both ESHU_AUTH_SECRET_ENC_KEY and ESHU_AUTH_SECRET_ENC_KEY_FILE
// empty) starts degraded with a nil keyring (logged at WARN with
// auth_keyring=nil_degraded; secret-backed writes, TOTP, and DB-backed
// OIDC/GitHub/SAML login fail closed at request time), whereas a
// malformed or short DEK refuses the boot, as it does in core-api. The
// OTEL providers (issue #513) build before the wiring and hand it
// non-nil Instruments; any later refusal shuts them down, and only a
// fully built wiring installs the otel global tracer.
//
// The first BuildAuthWiring always runs over a nil database and a nil
// governance audit store, so any provider-login configuration (OIDC,
// GitHub, SAML), which needs Postgres, refuses the boot exactly as
// before: G2 keeps the login flows dark. The exceptions are SAML with
// the cohesive auth writer pool configured (auth-G7a) and OIDC/GitHub
// with the same pool configured (auth-G7b): the probe does not see those
// activation variables, and the wave wirings parse them instead
// (authLibraryProbeGetenv). With the auth writer and audit pools
// configured the boot then builds the G2 library mux (buildAuthG2): a
// second wiring over the auth writer pool, the governance audit store
// over the audit pool, and the G2 NewCoreServeMux. It then builds the
// G3 library mux (buildAuthG3): a third wiring over the auth writer
// pool on the same auth chain. With the
// auth writer pool configured it builds the G4 library mux
// (buildAuthG4): a wiring over the auth writer pool, again on the same
// chain. The G5a and G5b steps
// (buildAuthG5a, buildAuthG5b) follow on the same chain, then the six G6
// and G7 class steps (buildAuthG6a .. buildAuthG7b), which build nothing
// until their L1 leaves land. Every error names the compute flag and never
// a DSN.
func buildLibraryAuthWith(getenv func(string) string, bootstrapMode, apiKey string, pools *authPools, sharedTel *telemetry, log *slog.Logger) (*libraryAuth, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cookieSecure, err := authhttp.ValidateCookieSecureMode(getenv(authhttp.CookieSecureModeEnv))
	if err != nil {
		return nil, fmt.Errorf("eshu-api: auth: library auth cookie mode: %w", err)
	}
	// Validate ESHU_AUTH_SAML_ENABLED before any BuildAuthWiring: core
	// parses it too (when the probe getenv does not hide it) and wraps the
	// strconv error, which quotes the raw value. authG7aSAMLLive refuses
	// a non-boolean naming the variable, never the value, on every path.
	if _, err := authG7aSAMLLive(getenv); err != nil {
		return nil, err
	}
	tel := sharedTel
	if tel == nil && pools != nil {
		tel = pools.pg.Telemetry()
	}
	if tel == nil {
		var err error
		tel, err = telemetryBuilder(getenv, log)
		if err != nil {
			return nil, fmt.Errorf("eshu-api: auth: otel providers: %w", err)
		}
	}
	wiring, err := auth.BuildWiring(auth.Deps{
		// The SAML provider list and the OAuth activation variables are
		// hidden from this probe once a wave can serve them
		// (authLibraryProbeGetenv, auth_g7a_boot.go).
		Getenv:        authLibraryProbeGetenv(getenv, pools),
		DB:            nil,
		Instruments:   tel.localInstruments,
		CookieSecure:  cookieSecure,
		BootstrapMode: bootstrapMode,
		// An untyped nil, never a typed-nil store: this probe build has
		// no audit pool.
		GovernanceAudit: nil,
		Logger:          log,
	})
	if err != nil {
		tel.shutdown(context.Background())
		return nil, fmt.Errorf("eshu-api: auth: library auth wiring: %w", err)
	}
	lib := &libraryAuth{
		wiring:        wiring,
		governance:    authhttp.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		cookieSecure:  cookieSecure,
		bootstrapMode: bootstrapMode,
		telemetry:     tel,
	}
	in := authLibraryInputs{
		getenv:        getenv,
		apiKey:        apiKey,
		unifiedAuth:   api.UnifiedAuthEnabled(getenv),
		cookieSecure:  cookieSecure,
		bootstrapMode: bootstrapMode,
		pools:         pools,
		log:           log,
	}
	// G2 first: it builds the shared auth chain the later muxes reuse.
	for _, build := range []func(*libraryAuth, authLibraryInputs) error{
		buildAuthG2, buildAuthG3, buildAuthG4, buildAuthG5a, buildAuthG5b,
		buildAuthG6a, buildAuthG6b, buildAuthG6c, buildAuthG6d, buildAuthG7a, buildAuthG7b,
	} {
		if err := build(lib, in); err != nil {
			tel.shutdown(context.Background())
			return nil, err
		}
	}
	tel.installGlobals()
	keyringState := authKeyringState(getenv)
	message := "library auth wiring built; no library route is mounted"
	if mounted := lib.mountedWaves(); len(mounted) > 0 {
		message = "library auth wiring built; " + strings.Join(mounted, ", ") + " routes are mounted"
	}
	attrs := []any{
		"auth_keyring", keyringState,
		"cookie_secure_mode", string(cookieSecure),
		"bootstrap_mode", bootstrapMode,
		"trace_export", tel.traceExport(),
		"auth_g2_mounted", lib.g2 != nil,
		"auth_g3_mounted", lib.g3 != nil,
		"auth_g4_mounted", lib.g4 != nil,
	}
	attrs = append(attrs, lib.authG5aLogAttrs()...)
	attrs = append(attrs, lib.authG5bLogAttrs()...)
	attrs = append(attrs, lib.authG6aLogAttrs()...)
	attrs = append(attrs, lib.authG6bLogAttrs()...)
	attrs = append(attrs, lib.authG6cLogAttrs()...)
	attrs = append(attrs, lib.authG6dLogAttrs()...)
	attrs = append(attrs, lib.authG7aLogAttrs()...)
	attrs = append(attrs, lib.authG7bLogAttrs()...)
	attrs = append(attrs, "auth_providers_login_kinds", strings.Join(authProviderLoginRuntime(lib, getenv).Kinds(), ","))
	if keyringState == "nil_degraded" {
		log.Warn(message, attrs...)
	} else {
		log.Info(message, attrs...)
	}
	return lib, nil
}

// authKeyringState reports whether the provider-config DEK environment
// is populated ("configured") or empty ("nil_degraded", coreserve v0.9.20
// (since #12273) degraded nil-keyring startup). Malformed or short keys fail
// earlier in BuildAuthWiring.
func authKeyringState(getenv func(string) string) string {
	if strings.TrimSpace(getenv("ESHU_AUTH_SECRET_ENC_KEY")) == "" &&
		strings.TrimSpace(getenv("ESHU_AUTH_SECRET_ENC_KEY_FILE")) == "" {
		return "nil_degraded"
	}
	return "configured"
}

// mountedWaves names the waves whose library mux the boot built, in wave
// order, for the library wiring info line.
func (lib *libraryAuth) mountedWaves() []string {
	var out []string
	for _, w := range []struct {
		name string
		mux  http.Handler
	}{
		{"auth-G2", lib.g2},
		{"auth-G3", lib.g3},
		{"auth-G4", lib.g4},
		{"auth-G5a", lib.g5a},
		{"auth-G5b", lib.g5b},
		{"auth-G6a", lib.g6a},
		{"auth-G6b", lib.g6b},
		{"auth-G6c", lib.g6c},
		{"auth-G6d", lib.g6d},
		{"auth-G7a", lib.g7a},
		{"auth-G7b", lib.g7b},
	} {
		if w.mux != nil {
			out = append(out, w.name)
		}
	}
	return out
}
