// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

const componentHomeEnvVar = "ESHU_COMPONENT_HOME"

// componentExtensionsPolicyEnvVars lists all 10 component trust and
// provenance policy env vars core-api reads into ComponentPolicy.
// coreserve v0.9.1 does not export ComponentPolicy, so setting any of
// these non-empty refuses boot fail-closed rather than silently serving
// zero-policy readback.
var componentExtensionsPolicyEnvVars = []string{
	"ESHU_COMPONENT_TRUST_MODE",
	"ESHU_COMPONENT_ALLOW_IDS",
	"ESHU_COMPONENT_ALLOW_PUBLISHERS",
	"ESHU_COMPONENT_REVOKE_IDS",
	"ESHU_COMPONENT_REVOKE_PUBLISHERS",
	"ESHU_COMPONENT_CORE_VERSION",
	"ESHU_COMPONENT_PROVENANCE_CERTIFICATE_IDENTITY",
	"ESHU_COMPONENT_PROVENANCE_OIDC_ISSUER",
	"ESHU_COMPONENT_PROVENANCE_PREDICATE_TYPE",
	"ESHU_COMPONENT_COSIGN_BINARY",
}

// componentExtensionsMuxBuilder is localquery.NewCoreServeMux; boot
// tests override it to verify owned-telemetry unwind on mux failure.
var componentExtensionsMuxBuilder = localquery.NewCoreServeMux

// applyComponentExtensionsCompute wires the filesystem-readback local
// compute lane (#210, #211) without boot-level OTEL providers.
// Production boot calls applyComponentExtensionsComputeWith to reuse or
// initialize otelsdk telemetry.
func applyComponentExtensionsCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	return applyComponentExtensionsComputeWith(nil, srv, getenv, apiKey, log)
}

// applyComponentExtensionsComputeWith wires the Wave 5 component
// extensions local compute lane (#210, #211) with zero DB, zero Graph,
// and zero poolbudget cost:
//
//   - Trimmed ESHU_QUERY_PROFILE neither "" nor "production": refuses
//     boot before touching OTEL or building the mux.
//   - Any of the 10 ESHU_COMPONENT_* policy/provenance env vars
//     non-empty after strings.TrimSpace: refuses boot fail-closed
//     because coreserve v0.9.1 cannot mirror non-zero ComponentPolicy.
//   - Empty apiKey (without unified auth): logs one ERROR naming
//     missing "enforcement source (shared key)" and leaves the library
//     slot nil without opening OTEL providers (compextReadGate answers
//     401 externally; direct terminal calls answer local 503).
//   - Configured enforcement: reuses an existing post-services
//     telemetry provider or initializes lane-owned otelsdk telemetry on
//     b.wave5Telemetry, builds localquery.NewCoreServeMux with DB: nil,
//     Graph: nil, ComponentHome: strings.TrimSpace(getenv(ESHU_COMPONENT_HOME)),
//     empty Getenv allowlist, zero ComponentPolicy, and production
//     profile, and attaches it via WithComponentExtensionsLibrary.
func applyComponentExtensionsComputeWith(b *boot, srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: component extensions compute: %s=%q in eshu-api's environment; the local lane answers as the production profile only (unset it or set production)", g2PureQueryProfileEnv, profile)
	}
	for _, envVar := range componentExtensionsPolicyEnvVars {
		if strings.TrimSpace(getenv(envVar)) != "" {
			return fmt.Errorf("eshu-api: component extensions compute: %s is set; coreserve v0.9.1 cannot mirror non-zero ComponentPolicy (unset %s)", envVar, envVar)
		}
	}
	if !laneEnforcementConfigured(b.unifiedAuthBoot(), apiKey) {
		log.Error("component extensions compute has no shared key; library slot remains nil",
			"missing", "enforcement source (shared key)")
		return nil
	}
	tel, owned, err := componentExtensionsLaneTelemetry(b, getenv, log)
	if err != nil {
		return fmt.Errorf("eshu-api: component extensions compute: otel providers: %w", err)
	}
	var instruments *localtelemetry.Instruments
	if tel != nil {
		instruments = tel.instruments
	}
	componentHome := strings.TrimSpace(getenv(componentHomeEnvVar))
	mux, err := newUnifiedMuxBuilder(b.unifiedAuthBoot(), componentExtensionsMuxBuilder)(componentExtensionsMuxDeps(componentHome, getenv, apiKey, instruments, log))
	if err != nil {
		if owned {
			tel.shutdown(context.Background())
		}
		return fmt.Errorf("eshu-api: component extensions compute: %w", err)
	}
	if owned {
		b.wave5Telemetry = tel
		b.opened(otelProvidersCloser, tel.shutdown)
		srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	if tel != nil {
		if tp := tel.providers.TracerProvider(); tp != nil {
			srv.WithLibraryTracerProvider(tp)
		}
	}
	srv.WithComponentExtensionsLibrary(mux)
	attrs := []any{
		"component_home_configured", componentHome != "",
		"request_budget_ms", api.ComponentExtensionsRequestBudget.Milliseconds(),
	}
	if tel != nil {
		attrs = append(attrs, "trace_export", tel.traceExport())
	}
	log.Info("component extensions compute lane wired", attrs...)
	return nil
}

func componentExtensionsLaneTelemetry(b *boot, getenv func(string) string, log *slog.Logger) (*telemetry, bool, error) {
	if b == nil {
		return nil, false, nil
	}
	if existing := existingPostServicesTelemetry(b); existing != nil {
		return existing, false, nil
	}
	tel, err := telemetryBuilder(getenv, log)
	if err != nil {
		return nil, false, err
	}
	return tel, true, nil
}

func componentExtensionsMuxDeps(componentHome string, getenv func(string) string, apiKey string, instruments *localtelemetry.Instruments, log *slog.Logger) localquery.CoreServeDeps {
	return localquery.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		ComponentHome:             componentHome,
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		AuthEnforcementConfigured: apiKey != "",
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   g2PureQueryProfile,
	}
}
