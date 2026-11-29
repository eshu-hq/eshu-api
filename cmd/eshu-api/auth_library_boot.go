// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// libraryAuth is the coreserve v0.2.0 auth wiring the flag-ON boot
// builds (issue #508). No route mounts it on this build: G2 mounts
// the authed library routes and adds the session and governance-audit
// pools. Until then the wiring proves at boot that the deployment's
// auth configuration is one the library accepts, the same startup
// check core-api runs.
type libraryAuth struct {
	// wiring is the auth-family handler set from BuildAuthWiring. It is
	// built over a nil database, so every DB-backed route it holds
	// would fail closed at request time.
	wiring *coreserve.CoreAuthWiring
	// governance is the hosted-governance posture for
	// CoreServeDeps.Governance, loaded the way core-api loads it. It
	// must never be left zero: the zero value admits all-scope bearers.
	governance coreserve.GovernanceStatusConfig
	// telemetry is the OTEL providers and the Instruments the wiring
	// was built with (issue #513). The drain shuts it down first.
	telemetry *telemetry
}

// buildLibraryAuth builds the library auth wiring for the flag-ON
// boot, in core-api's order: cookie-secure mode, then BuildAuthWiring,
// then the governance posture. It passes the real environment through
// unfiltered, so the provider-config DEK (ESHU_AUTH_SECRET_ENC_KEY or
// its _FILE twin) must be valid: an unset or malformed key refuses the
// boot, as it does in core-api. The OTEL providers (issue #513) build
// before the wiring and hand it non-nil Instruments; any later refusal
// shuts them down, and only a fully built wiring installs the otel
// global tracer. The database and the governance audit store stay nil
// in this leaf, so any provider-login configuration (OIDC, GitHub,
// SAML), which needs Postgres, also refuses the boot. Every error
// names the compute flag.
func buildLibraryAuth(getenv func(string) string, bootstrapMode, apiKey string, log *slog.Logger) (*libraryAuth, error) {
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
		// An untyped nil, never a typed-nil store: no audit pool is
		// wired in this leaf.
		GovernanceAudit: nil,
		Logger:          log,
	})
	if err != nil {
		tel.shutdown(context.Background())
		return nil, fmt.Errorf("eshu-api: %s on: library auth wiring: %w", api.AuthComputeEnvVar, err)
	}
	governance := coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != "")
	tel.installGlobals()
	log.Info("library auth wiring built; no library route is mounted",
		"flag", api.AuthComputeEnvVar,
		"cookie_secure_mode", string(cookieSecure),
		"bootstrap_mode", bootstrapMode,
		"trace_export", tel.traceExport(),
	)
	return &libraryAuth{wiring: wiring, governance: governance, telemetry: tel}, nil
}
