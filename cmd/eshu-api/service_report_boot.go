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

var serviceReportComposeMounter = coreserve.MountServiceReportCompose

// applyServiceReportCompute reads ESHU_API_SERVICE_REPORT_COMPUTE once at
// boot and wires the storeless service-report compose local compute lane
// (#442) without boot-level OTEL providers. Production boot calls
// applyServiceReportComputeWith to reuse or initialize otelsdk telemetry.
func applyServiceReportCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	return applyServiceReportComputeWith(nil, srv, getenv, apiKey, log)
}

// applyServiceReportComputeWith wires the storeless POST
// /api/v0/service/report/compose local compute lane (#442) with zero
// poolbudget entry and, when b is non-nil and the lane is enabled with a
// non-empty shared key, reuses or builds the boot's otelsdk telemetry:
//
//   - Flag OFF (default): reads only ESHU_API_SERVICE_REPORT_COMPUTE and
//     builds nothing.
//   - Flag ON with trimmed ESHU_QUERY_PROFILE neither "" nor "production":
//     refuses boot before touching OTEL or building the mux.
//   - Flag ON with empty apiKey: logs one ERROR naming missing
//     "enforcement source (shared key)" and leaves the library slot nil
//     without building OTEL providers (leafbWaveGate answers 401 externally).
//   - Flag ON with apiKey: acquires telemetry via g2PureLaneTelemetry
//     (reusing an earlier active lane or building owned otelsdk providers
//     registered on b), mounts coreserve.MountServiceReportCompose on a
//     dedicated *http.ServeMux, attaches it via WithServiceReportLibrary,
//     and wires WithLibraryTracerProvider when a TracerProvider is active.
func applyServiceReportComputeWith(b *boot, srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	on := api.ServiceReportComputeEnabled(getenv)
	srv.WithServiceReportCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: service report compose compute: %s=%q in eshu-api's environment; the local lane answers as the production profile only (unset it or set production)", g2PureQueryProfileEnv, profile)
	}
	if !laneEnforcementConfigured(b.unifiedAuthBoot(), apiKey) {
		log.Error("service report compose compute is on but there is no shared key; library slot remains nil",
			"missing", "enforcement source (shared key)")
		return nil
	}
	tel, owned, err := g2PureLaneTelemetry(b, getenv, log)
	if err != nil {
		return fmt.Errorf("eshu-api: service report compose compute: otel providers: %w", err)
	}
	mux := http.NewServeMux()
	if err := serviceReportComposeMounter(mux); err != nil {
		if owned {
			tel.shutdown(context.Background())
		}
		return fmt.Errorf("eshu-api: service report compose compute: %w", err)
	}
	if tel != nil {
		if b != nil {
			b.g2PureTel = tel
		}
		if owned {
			srv.WithMetricsAppender(tel.writeMetrics)
			tel.installGlobals()
		}
		if tp := tel.providers.TracerProvider(); tp != nil {
			srv.WithLibraryTracerProvider(tp)
		}
	}
	srv.WithServiceReportLibrary(wrapCoreAuthWithUnified(b.unifiedAuthBoot(), mux))
	attrs := []any{"service_report_compose", true}
	if tel != nil {
		attrs = append(attrs, "trace_export", tel.traceExport())
	}
	log.Info("service report compose compute lane wired", attrs...)
	return nil
}
