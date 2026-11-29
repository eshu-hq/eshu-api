// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// libraryAuth is the coreserve v0.2.0 auth wiring the flag-ON boot
// builds (issue #508). With both auth library pools configured (issue
// #514, auth-G2 L1) it also carries the one library mux the G2 seam
// serves; otherwise no route mounts it and the wiring only proves at
// boot that the deployment's auth configuration is one the library
// accepts, the same startup check core-api runs.
type libraryAuth struct {
	// wiring is the auth-family handler set from BuildAuthWiring: over
	// the session pool when g2 is mounted, over a nil database
	// otherwise (every DB-backed route it holds would fail closed).
	wiring *coreserve.CoreAuthWiring
	// governance is the hosted-governance posture for
	// CoreServeDeps.Governance, loaded the way core-api loads it. It
	// must never be left zero: the zero value admits all-scope bearers.
	governance coreserve.GovernanceStatusConfig
	// telemetry is the OTEL providers and the Instruments the wiring
	// was built with (issue #513). The drain shuts it down first.
	telemetry *telemetry
	// g2 is the NewCoreServeMux behind the G2 seam (issue #514), or nil
	// when a pool is absent: the G2 routes then answer the G1 local 503.
	g2 http.Handler
}

// buildLibraryAuthWith builds the library auth wiring for the flag-ON
// boot, in core-api's order: cookie-secure mode, then BuildAuthWiring,
// then the governance posture. It passes the real environment through
// unfiltered, so the provider-config DEK (ESHU_AUTH_SECRET_ENC_KEY or
// its _FILE twin) must be valid: an unset or malformed key refuses the
// boot, as it does in core-api. The OTEL providers (issue #513) build
// before the wiring and hand it non-nil Instruments; any later refusal
// shuts them down, and only a fully built wiring installs the otel
// global tracer.
//
// The first BuildAuthWiring always runs over a nil database and a nil
// governance audit store, so any provider-login configuration (OIDC,
// GitHub, SAML), which needs Postgres, refuses the boot exactly as
// before: G2 keeps the login flows dark. With both pools configured the
// boot then builds the G2 library mux (buildAuthG2): a second wiring
// over the session pool, the governance audit store over the audit
// pool, and the one NewCoreServeMux. Every error names the compute flag
// and never a DSN.
func buildLibraryAuthWith(getenv func(string) string, bootstrapMode, apiKey string, pools *authwrite.Pools, log *slog.Logger) (*libraryAuth, error) {
	cookieSecure, err := coreserve.ValidateCookieSecureMode(getenv(coreserve.CookieSecureModeEnv))
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: library auth cookie mode: %w", api.AuthComputeEnvVar, err)
	}
	tel, err := telemetryBuilder(getenv, log)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: otel providers: %w", api.AuthComputeEnvVar, err)
	}
	wiring, err := coreserve.BuildAuthWiring(coreserve.AuthWiringDeps{
		Getenv:        getenv,
		DB:            nil,
		Instruments:   tel.instruments,
		CookieSecure:  cookieSecure,
		BootstrapMode: bootstrapMode,
		// An untyped nil, never a typed-nil store: this probe build has
		// no audit pool.
		GovernanceAudit: nil,
		Logger:          log,
	})
	if err != nil {
		tel.shutdown(context.Background())
		return nil, fmt.Errorf("eshu-api: %s on: library auth wiring: %w", api.AuthComputeEnvVar, err)
	}
	lib := &libraryAuth{
		wiring:     wiring,
		governance: coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		telemetry:  tel,
	}
	if err := buildAuthG2(lib, authG2Inputs{
		getenv:        getenv,
		apiKey:        apiKey,
		cookieSecure:  cookieSecure,
		bootstrapMode: bootstrapMode,
		pools:         pools,
		log:           log,
	}); err != nil {
		tel.shutdown(context.Background())
		return nil, err
	}
	tel.installGlobals()
	message := "library auth wiring built; no library route is mounted"
	if lib.g2 != nil {
		message = "library auth wiring built; auth-G2 routes are mounted"
	}
	log.Info(message,
		"flag", api.AuthComputeEnvVar,
		"cookie_secure_mode", string(cookieSecure),
		"bootstrap_mode", bootstrapMode,
		"trace_export", tel.traceExport(),
		"auth_g2_mounted", lib.g2 != nil,
	)
	return lib, nil
}
