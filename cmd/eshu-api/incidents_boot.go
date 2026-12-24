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
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/incidentread"
)

func init() {
	registerWaveLaneWirer(api.WaveLaneIncident, wireIncidentCompute)
}

const (
	incidentReadPoolCloser = "incident_read_pool"
	incidentProbeRole      = "incident reader"
	incidentQueryProfile   = coreserve.QueryProfile("production")
	incidentGraphSpanName  = "incident graph read"
	incidentGraphBackend   = coreserve.GraphBackendNeo4j
)

type incidentMuxConfig struct {
	unified     *unifiedAuthBoot
	getenv      func(string) string
	apiKey      string
	db          *sql.DB
	graph       coreserve.GraphQuery
	instruments *coreserve.Instruments
	log         *slog.Logger
}

type incidentReaderRuntime struct {
	b              *boot
	srv            *api.Server
	unified        *unifiedAuthBoot
	getenv         func(string) string
	apiKey         string
	graph          *graphReadRuntime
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
		unified:        deps.unifiedAuth(),
		getenv:         getenv,
		apiKey:         deps.APIKey,
		graph:          deps.Graph,
		log:            log,
		probe:          incidentread.Probe,
		open:           incidentread.Open,
		buildTelemetry: telemetryBuilder,
		buildMux:       buildIncidentMux,
	}
}

// wireIncidentCompute wires GET /api/v0/incidents/{incident_id}/context plus
// the v0.9.18 fleet incident & PagerDuty routes (/incidents, /incidents/services,
// /incidents/escalation-policies, /incidents/oncall, and their /api/v1 aliases).
// Unset DSN leaves the lane unconfigured (local 503) without opening a pool.
func wireIncidentCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return newIncidentReaderRuntime(deps).wire()
}

func (rt *incidentReaderRuntime) wire() (http.Handler, []string, error) {
	if !envPresent(rt.getenv, incidentread.DSNEnv) {
		return nil, []string{"reader pool (" + incidentread.DSNEnv + ")"}, nil
	}
	if profile := rt.getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("incident compute: %s=%q in eshu-api's environment; the incident lane answers as the %s profile only (unset it or set %s)",
			contentQueryProfileEnv, profile, incidentQueryProfile, incidentQueryProfile)
	}
	if !laneEnforcementConfigured(rt.unified, rt.apiKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	cfg, err := incidentread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + incidentread.DSNEnv + ")"}, nil
	}
	graph, err := rt.incidentGraph()
	if err != nil {
		return nil, nil, err
	}
	bootDeps := waveLaneBootDeps{
		Boot:           rt.b,
		Getenv:         rt.getenv,
		Log:            rt.log,
		buildTelemetry: rt.buildTelemetry,
	}
	total, err := bootDeps.reservePrimaryLinePool(incidentProbeRole, cfg.MaxConns())
	if err != nil {
		return nil, nil, err
	}
	rt.log.Info("incident reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", total)

	tel, owned, err := bootDeps.waveTelemetry()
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
		unified:     rt.unified,
		getenv:      rt.getenv,
		apiKey:      rt.apiKey,
		db:          db,
		graph:       graph,
		instruments: tel.instruments,
		log:         rt.log,
	})
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

// incidentGraph returns the shared graph runner for incident fleet and
// context graph enrichment, or an untyped nil when the graph-read opt-in
// is absent. Invalid graph configuration fails closed before opening the
// Postgres reader pool.
func (rt *incidentReaderRuntime) incidentGraph() (coreserve.GraphQuery, error) {
	if rt.graph == nil {
		return nil, nil
	}
	if !envPresent(rt.getenv, graphread.EnvURI) {
		if rt.log != nil {
			rt.log.Warn("incident graph reads are unconfigured; graph-bound filters and graph enrichments degrade",
				"missing", "graph read ("+graphread.EnvURI+")")
		}
		return nil, nil
	}
	_, enabled, err := rt.graph.load()
	if err != nil {
		return nil, fmt.Errorf("eshu-api: incident compute: %w", err)
	}
	var runner *graphread.QueryRunner
	if enabled {
		source, err := rt.graph.open()
		if err != nil {
			return nil, fmt.Errorf("eshu-api: incident compute: %w", err)
		}
		if source != nil {
			runner = source.QueryRunner().WithSpanName(incidentGraphSpanName)
		}
	}
	if runner == nil {
		if rt.log != nil {
			rt.log.Warn("incident graph reads are unconfigured; graph-bound filters and graph enrichments degrade",
				"missing", "graph read ("+graphread.EnvURI+")")
		}
		return nil, nil
	}
	return runner, nil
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

func incidentCoreServeDeps(cfg incidentMuxConfig) coreserve.CoreServeDeps {
	return coreserve.CoreServeDeps{
		DB:                        cfg.db,
		Graph:                     cfg.graph,
		GraphBackend:              incidentGraphBackend,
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
	}
}

func buildIncidentMux(cfg incidentMuxConfig) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(cfg.unified, incidentCoreServeDeps(cfg))
	if err != nil {
		return nil, fmt.Errorf("eshu-api: incident compute: %w", err)
	}
	return mux, nil
}
