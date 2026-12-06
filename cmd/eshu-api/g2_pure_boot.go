// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	// g2PureQueryProfileEnv is checked in eshu-api's own environment
	// when either storeless G2 local compute lane is enabled.
	g2PureQueryProfileEnv = "ESHU_QUERY_PROFILE"

	// g2PureQueryProfile is the only query profile the storeless G2
	// compute mux answers as.
	g2PureQueryProfile = coreserve.QueryProfile("production")
)

// applyG2PureCompute reads ESHU_API_SURFACE_INVENTORY_COMPUTE and
// ESHU_API_VISUALIZATIONS_COMPUTE once at boot and wires the storeless
// local compute lanes (#312, #445) without boot-level OTEL providers.
// Production boot calls applyG2PureComputeWith to reuse or initialize
// otelsdk telemetry.
func applyG2PureCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	return applyG2PureComputeWith(nil, srv, getenv, apiKey, log)
}

// applyG2PureComputeWith wires the storeless G2 local compute lanes
// (#312, #445) with zero poolbudget entry and, when b is non-nil and
// either lane is enabled with a non-empty shared key, reuses or builds
// the boot's otelsdk telemetry:
//
//   - Both OFF (default): reads only the two flags and builds nothing.
//   - Either ON with trimmed ESHU_QUERY_PROFILE neither "" nor "production":
//     refuses boot before touching OTEL or building the mux.
//   - Either ON with empty apiKey: logs one ERROR naming missing
//     "enforcement source (shared key)" and leaves both library slots nil
//     without building OTEL providers (g2ReadGate answers 401 externally).
//   - Either ON with apiKey: acquires telemetry (reusing an earlier
//     active lane or building owned otelsdk providers registered on b),
//     builds ONE coreserve.NewCoreServeMux with DB: nil, Graph: nil,
//     and attaches it to each enabled lane.
func applyG2PureComputeWith(b *boot, srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	surfaceOn := api.SurfaceInventoryComputeEnabled(getenv)
	vizOn := api.VisualizationsComputeEnabled(getenv)
	srv.WithSurfaceInventoryCompute(surfaceOn)
	srv.WithVisualizationsCompute(vizOn)
	if !surfaceOn && !vizOn {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: g2 storeless compute: %s=%q in eshu-api's environment; the local lane answers as the production profile only (unset it or set production)", g2PureQueryProfileEnv, profile)
	}
	if !laneEnforcementConfigured(b.unifiedAuthBoot(), apiKey) {
		log.Error("g2 storeless compute is on but there is no shared key; both library slots remain nil",
			"missing", "enforcement source (shared key)")
		return nil
	}
	tel, owned, err := g2PureLaneTelemetry(b, getenv, log)
	if err != nil {
		return fmt.Errorf("eshu-api: g2 storeless compute: otel providers: %w", err)
	}
	var instruments *coreserve.Instruments
	if tel != nil {
		instruments = tel.instruments
	}
	mux, err := buildG2PureMuxWithUnified(b.unifiedAuthBoot(), getenv, apiKey, instruments, log)
	if err != nil {
		if owned {
			tel.shutdown(context.Background())
		}
		return fmt.Errorf("eshu-api: g2 storeless compute: %w", err)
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
	if surfaceOn {
		srv.WithSurfaceInventoryLibrary(mux)
	}
	if vizOn {
		srv.WithVisualizationsLibrary(mux)
	}
	attrs := []any{
		"surface_inventory", surfaceOn,
		"visualizations", vizOn,
	}
	if tel != nil {
		attrs = append(attrs, "trace_export", tel.traceExport())
	}
	log.Info("g2 storeless compute lanes wired", attrs...)
	return nil
}

func g2PureLaneTelemetry(b *boot, getenv func(string) string, log *slog.Logger) (*telemetry, bool, error) {
	if b == nil {
		return nil, false, nil
	}
	if existing := existingBootTelemetry(b); existing != nil {
		return existing, false, nil
	}
	tel, err := telemetryBuilder(getenv, log)
	if err != nil {
		return nil, false, err
	}
	b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

func existingBootTelemetry(b *boot) *telemetry {
	for _, tel := range []func() *telemetry{
		func() *telemetry {
			if b.libraryAuth != nil {
				return b.libraryAuth.telemetry
			}
			return nil
		},
		func() *telemetry {
			if b.adminMutation != nil {
				return b.adminMutation.tel
			}
			return nil
		},
		func() *telemetry {
			if b.collectorFailureReader != nil {
				return b.collectorFailureReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.supplyChainReader != nil {
				return b.supplyChainReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.supplyChainSuppressionWriter != nil {
				return b.supplyChainSuppressionWriter.tel
			}
			return nil
		},
		func() *telemetry {
			if b.codeFlowReader != nil {
				return b.codeFlowReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.codeStores != nil {
				return b.codeStores.tel
			}
			return nil
		},
		func() *telemetry {
			if b.statusReader != nil {
				return b.statusReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.impactReader != nil {
				return b.impactReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.repositoriesReader != nil {
				return b.repositoriesReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.findingsReader != nil {
				return b.findingsReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.packageRegistryReader != nil {
				return b.packageRegistryReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.contentReader != nil {
				return b.contentReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.searchReader != nil {
				return b.searchReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.workItemReader != nil {
				return b.workItemReader.tel
			}
			return nil
		},
		func() *telemetry {
			if b.serviceCatalogReader != nil {
				return b.serviceCatalogReader.tel
			}
			return nil
		},
		func() *telemetry {
			return b.waveTelemetry
		},
		func() *telemetry {
			if b.servicesReader != nil {
				return b.servicesReader.tel
			}
			return nil
		},
		func() *telemetry {
			return b.g2PureTel
		},
	} {
		if t := tel(); t != nil {
			return t
		}
	}
	return nil
}

func g2PureQueryProfileValid(value string) bool {
	switch strings.TrimSpace(value) {
	case "", string(g2PureQueryProfile):
		return true
	}
	return false
}

func g2PureMuxDeps(getenv func(string) string, apiKey string, log *slog.Logger) coreserve.CoreServeDeps {
	return g2PureMuxDepsWithInstruments(getenv, apiKey, nil, log)
}

func g2PureMuxDepsWithInstruments(getenv func(string) string, apiKey string, instruments *coreserve.Instruments, log *slog.Logger) coreserve.CoreServeDeps {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   g2PureQueryProfile,
	}
}

func buildG2PureMux(getenv func(string) string, apiKey string, log *slog.Logger) (http.Handler, error) {
	return buildG2PureMuxWithInstruments(getenv, apiKey, nil, log)
}

func buildG2PureMuxWithInstruments(getenv func(string) string, apiKey string, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildG2PureMuxWithUnified(nil, getenv, apiKey, instruments, log)
}

func buildG2PureMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return newCoreServeMuxWithUnified(unified, g2PureMuxDepsWithInstruments(getenv, apiKey, instruments, log))
}
