// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

func init() {
	registerWaveLaneWirer(api.WaveLaneIncident, wireIncidentCompute)
}

const (
	incidentProbeRole     = "incident reader"
	incidentQueryProfile  = localquery.QueryProfile("production")
	incidentGraphSpanName = "incident graph read"
	incidentGraphBackend  = localquery.GraphBackendNeo4j
)

type incidentMuxConfig struct {
	unified     *unifiedAuthBoot
	getenv      func(string) string
	apiKey      string
	db          *sql.DB
	graph       localquery.GraphQuery
	instruments *localtelemetry.Instruments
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
	if !envPresent(rt.getenv, pgpools.ReadDSNEnv) {
		return nil, []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}, nil
	}
	if profile := rt.getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("incident compute: %s=%q in eshu-api's environment; the incident lane answers as the %s profile only (unset it or set %s)",
			contentQueryProfileEnv, profile, incidentQueryProfile, incidentQueryProfile)
	}
	if !laneEnforcementConfigured(rt.unified, rt.apiKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	db, missing := rt.b.pgRead()
	if len(missing) > 0 {
		return nil, missing, nil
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
	tel, owned, err := bootDeps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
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
func (rt *incidentReaderRuntime) incidentGraph() (localquery.GraphQuery, error) {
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

func incidentCoreServeDeps(cfg incidentMuxConfig) localquery.CoreServeDeps {
	return localquery.CoreServeDeps{
		DB:                        cfg.db,
		Graph:                     cfg.graph,
		GraphBackend:              incidentGraphBackend,
		Getenv:                    func(string) string { return "" },
		APIKey:                    cfg.apiKey,
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		AuthEnforcementConfigured: cfg.apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(cfg.getenv, cfg.apiKey != ""),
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
