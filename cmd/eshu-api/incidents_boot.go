// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/incidentread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

func init() {
	registerWaveLaneWirer(api.WaveLaneIncident, wireIncidentCompute)
}

const (
	incidentReadPoolCloser = "incident_read_pool"
	incidentProbeRole      = "incident reader"
	incidentQueryProfile   = coreserve.QueryProfile("production")
)

type incidentMuxConfig struct {
	getenv      func(string) string
	apiKey      string
	db          *sql.DB
	instruments *coreserve.Instruments
	log         *slog.Logger
}

type incidentReaderRuntime struct {
	b              *boot
	srv            *api.Server
	getenv         func(string) string
	apiKey         string
	log            *slog.Logger
	probe          func(context.Context, *sql.DB) (incidentread.Report, error)
	open           func(incidentread.Config, incidentread.OpenOptions) (*sql.DB, error)
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)
	buildMux       func(incidentMuxConfig) (http.Handler, error)
}

func newIncidentReaderRuntime(deps waveLaneBootDeps) *incidentReaderRuntime {
	getenv := deps.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	b := deps.Boot
	if b == nil {
		b = &boot{api: deps.Server}
	}
	return &incidentReaderRuntime{
		b:              b,
		srv:            deps.Server,
		getenv:         getenv,
		apiKey:         deps.APIKey,
		log:            log,
		probe:          incidentread.Probe,
		open:           incidentread.Open,
		buildTelemetry: telemetryBuilder,
		buildMux:       buildIncidentMux,
	}
}

// wireIncidentCompute wires GET /api/v0/incidents/{incident_id}/context (and its
// /api/v1 alias) when ESHU_API_INCIDENT_COMPUTE is on. It is invoked only when
// the flag is enabled, so flag-OFF leaves DSNs unread and opens no pool.
func wireIncidentCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return newIncidentReaderRuntime(deps).wire()
}

func (rt *incidentReaderRuntime) wire() (http.Handler, []string, error) {
	if profile := rt.getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("incident compute: %s=%q in eshu-api's environment; the incident lane answers as the %s profile only (unset it or set %s)",
			contentQueryProfileEnv, profile, incidentQueryProfile, incidentQueryProfile)
	}
	if rt.apiKey == "" {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	cfg, err := incidentread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + incidentread.DSNEnv + ")"}, nil
	}
	terms := rt.incidentPrimaryLine(cfg.MaxConns())
	total := 0
	parts := make([]string, 0, len(terms))
	for _, term := range terms {
		total = poolbudget.SaturatingAdd(total, term.conns)
		parts = append(parts, fmt.Sprintf("%s %d", term.name, term.conns))
	}
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return nil, nil, fmt.Errorf("primary-line pool budget (%s per replica, share %d): %w",
			strings.Join(parts, " + "), poolbudget.PrimaryPerReplicaShare(), err)
	}
	rt.log.Info("incident reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", poolbudget.PrimaryLine(total).Total())

	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return nil, nil, err
	}
	countFailure, err := tel.providers.RegisterConnectFailures(incidentread.PoolName, incidentread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, incidentread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	rt.b.opened(incidentReadPoolCloser, func(context.Context) { _ = db.Close() })
	if err := tel.providers.RegisterDBStats(incidentread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	if missing := probeIncidentRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	mux, err := rt.buildMux(incidentMuxConfig{
		getenv:      rt.getenv,
		apiKey:      rt.apiKey,
		db:          db,
		instruments: tel.instruments,
		log:         rt.log,
	})
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func (rt *incidentReaderRuntime) incidentPrimaryLine(own int) []primaryLineTerm {
	writers := 0
	if m := rt.b.adminMutation; m != nil {
		writers = m.perReplicaConns
	}
	return []primaryLineTerm{
		{"auth", authPerReplicaConns(rt.b.authPools)},
		{"adminwrite", writers},
		{"delta-union reader", rt.b.deltaUnionPerReplicaConns},
		{"collector-failure reader", collectorReaderPerReplicaConns(rt.b)},
		{"supply-chain reader", supplyChainReaderPerReplicaConns(rt.b)},
		{"supply-chain suppression writer", supplyChainSuppressionWriterPerReplicaConns(rt.b)},
		{"code-flow reader", codeFlowReaderPerReplicaConns(rt.b)},
		{"code-content reader", codeContentReaderPerReplicaConns(rt.b)},
		{"status reader", statusReaderPerReplicaConns(rt.b)},
		{"impact reader", impactReaderPerReplicaConns(rt.b)},
		{"repositories reader", repositoriesReaderPerReplicaConns(rt.b)},
		{"findings reader", findingsReaderPerReplicaConns(rt.b)},
		{"package registry reader", packageRegistryReaderPerReplicaConns(rt.b)},
		{"content reader", contentReaderPerReplicaConns(rt.b)},
		{"incident reader", own},
	}
}

func contentReaderPerReplicaConns(b *boot) int {
	if b == nil || b.contentReader == nil || b.contentReader.db == nil {
		return 0
	}
	return b.contentReader.db.Stats().MaxOpenConnections
}

func probeIncidentRole(ctx context.Context, probe func(context.Context, *sql.DB) (incidentread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("incident schema probe failed",
			"role", incidentProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", incidentProbeRole, reason)}
	}
	attrs := []any{
		"role", incidentProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == incidentread.VerdictCompatible {
		log.Info("incident schema probe passed", attrs...)
		return nil
	}
	log.Warn("incident schema probe did not pass; incident reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		incidentProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
}

func (rt *incidentReaderRuntime) laneTelemetry() (*telemetry, bool, error) {
	b := rt.b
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
	} {
		if t := tel(); t != nil {
			return t, false, nil
		}
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

func buildIncidentMux(cfg incidentMuxConfig) (http.Handler, error) {
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        cfg.db,
		Getenv:                    func(string) string { return "" },
		APIKey:                    cfg.apiKey,
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		AuthEnforcementConfigured: cfg.apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(cfg.getenv, cfg.apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               cfg.instruments,
		Logger:                    cfg.log,
		Profile:                   incidentQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: incident compute (%s): %w", api.IncidentComputeEnvVar, err)
	}
	return mux, nil
}
