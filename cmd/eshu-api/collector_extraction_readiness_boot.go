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
)

var collectorExtractionReadinessMuxBuilder = buildG2PureMuxWithInstruments

// applyCollectorExtractionReadinessCompute reads
// ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE once at boot and wires the
// storeless collector-extraction-readiness local compute lane (#206, #207)
// without boot-level OTEL providers. Production boot calls
// applyCollectorExtractionReadinessComputeWith to reuse or initialize otelsdk
// telemetry.
func applyCollectorExtractionReadinessCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	return applyCollectorExtractionReadinessComputeWith(nil, srv, getenv, apiKey, log)
}

// applyCollectorExtractionReadinessComputeWith wires the storeless
// GET /api/v0/collector-extraction-readiness (#206) and
// GET /api/v0/collector-extraction-readiness/{family} (#207) local compute
// lane with zero poolbudget entry and, when b is non-nil and the lane is
// enabled with a non-empty shared key, reuses or builds the boot's otelsdk
// telemetry:
//
//   - Flag OFF (default): reads only
//     ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE and builds nothing.
//   - Flag ON with trimmed ESHU_QUERY_PROFILE neither "" nor "production":
//     refuses boot before touching OTEL or building the mux.
//   - Flag ON with empty apiKey: logs one ERROR naming missing
//     "enforcement source (shared key)" and leaves the library slot nil
//     without building OTEL providers (g2ReadGate answers 401 externally).
//   - Flag ON with apiKey: acquires telemetry (reusing an earlier active lane
//     via existingPostServicesTelemetry or building owned otelsdk providers via
//     g2PureLaneTelemetry), builds coreserve.NewCoreServeMux via
//     buildG2PureMuxWithInstruments (DB: nil, Graph: nil, empty Getenv,
//     ScopedTokenResolver: nil, GovernanceAudit: nil, Profile: "production"),
//     attaches it via WithCollectorExtractionReadinessLibrary, and wires
//     WithLibraryTracerProvider when a TracerProvider is active.
func applyCollectorExtractionReadinessComputeWith(b *boot, srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	on := api.CollectorExtractionReadinessComputeEnabled(getenv)
	srv.WithCollectorExtractionReadinessCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: collector extraction readiness compute: %s=%q in eshu-api's environment; the local lane answers as the production profile only (unset it or set production)", g2PureQueryProfileEnv, profile)
	}
	if !laneEnforcementConfigured(b.unifiedAuthBoot(), apiKey) {
		log.Error("collector extraction readiness compute is on but there is no shared key; library slot remains nil",
			"missing", "enforcement source (shared key)")
		return nil
	}
	var (
		tel   *telemetry
		owned bool
		err   error
	)
	if existing := existingPostServicesTelemetry(b); existing != nil {
		tel = existing
	} else {
		tel, owned, err = g2PureLaneTelemetry(b, getenv, log)
		if err != nil {
			return fmt.Errorf("eshu-api: collector extraction readiness compute: otel providers: %w", err)
		}
	}
	var instruments *coreserve.Instruments
	if tel != nil {
		instruments = tel.instruments
	}
	var mux http.Handler
	if unified := b.unifiedAuthBoot(); unified != nil {
		mux, err = buildG2PureMuxWithUnified(unified, getenv, apiKey, instruments, log)
	} else {
		mux, err = collectorExtractionReadinessMuxBuilder(getenv, apiKey, instruments, log)
	}
	if err != nil {
		if owned {
			tel.shutdown(context.Background())
		}
		return fmt.Errorf("eshu-api: collector extraction readiness compute: %w", err)
	}
	if tel != nil {
		if b != nil {
			b.wave5Telemetry = tel
			if b.g2PureTel == nil {
				b.g2PureTel = tel
			}
		}
		if owned {
			srv.WithMetricsAppender(tel.writeMetrics)
			tel.installGlobals()
		}
		if tp := tel.providers.TracerProvider(); tp != nil {
			srv.WithLibraryTracerProvider(tp)
		}
	}
	srv.WithCollectorExtractionReadinessLibrary(mux)
	attrs := []any{"collector_extraction_readiness", true}
	if tel != nil {
		attrs = append(attrs, "trace_export", tel.traceExport())
	}
	log.Info("collector extraction readiness compute lane wired", attrs...)
	return nil
}
