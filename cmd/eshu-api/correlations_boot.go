// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"sync"
	"weak"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// correlationsReadPoolCloser is the drain closer name of the shared
// correlations reader pool (epic eshu-hq/eshu-api#69 Wave 2:
// kubernetes #244 and observability #246).
const (
	correlationsReadPoolCloser = "correlations_read_pool"
	correlationsProbeRole      = "correlations reader"
	correlationsQueryProfile   = coreserve.QueryProfile("production")
	// kubernetesGraphSpanName is the store span recorded on the shared
	// graphread QueryRunner for correlations graph reads.
	kubernetesGraphSpanName = "kubernetes graph read"
	// correlationsGraphBackend is pinned: an empty GraphBackend would
	// select core's NornicDB dialect.
	correlationsGraphBackend = coreserve.GraphBackendNeo4j
)

func init() {
	registerWaveLaneWirer(api.WaveLaneKubernetes, wireCorrelationsWaveLane)
	registerWaveLaneWirer(api.WaveLaneObservability, wireCorrelationsWaveLane)
}

type correlationsMuxBuilder func(getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error)

// correlationsLaneRuntime opens the shared correlations reader pool,
// probes the role, and builds the coreserve mux at most once per boot.
// Both WaveLaneKubernetes (#244) and WaveLaneObservability (#246) share
// one runtime per *boot so enabling both flags opens one pool and one
// mux while keeping each flag independently toggleable.
//
// The graph is optional and asked only when the kubernetes flag is ON
// (v0.9.14, eshu-hq/eshu#12426): with it, core serves
// GET /api/v0/kubernetes/topology/{object_id} and the repo_id filter on
// /api/v0/kubernetes/resources and /api/v0/kubernetes/resources/summary;
// without it, core answers its own 503 on those three and every
// PostgreSQL-only read still serves. An observability-only boot never
// loads the graph-read credential.
type correlationsLaneRuntime struct {
	srv     *api.Server
	unified *unifiedAuthBoot
	getenv  func(string) string
	apiKey  string
	graph   *graphReadRuntime
	log     *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)
	buildMux       correlationsMuxBuilder

	mu      sync.Mutex
	built   bool
	handler http.Handler
	missing []string
	err     error
}

var (
	correlationsBootMu    sync.Mutex
	correlationsBootCache = map[weak.Pointer[boot]]*correlationsLaneRuntime{}
)

func correlationsRuntimeFor(deps waveLaneBootDeps) *correlationsLaneRuntime {
	if deps.Boot == nil {
		return newCorrelationsLaneRuntime(deps)
	}
	wp := weak.Make(deps.Boot)
	correlationsBootMu.Lock()
	defer correlationsBootMu.Unlock()
	if rt, ok := correlationsBootCache[wp]; ok {
		return rt
	}
	rt := newCorrelationsLaneRuntime(deps)
	correlationsBootCache[wp] = rt
	runtime.AddCleanup(deps.Boot, func(key weak.Pointer[boot]) {
		correlationsBootMu.Lock()
		delete(correlationsBootCache, key)
		correlationsBootMu.Unlock()
	}, wp)
	return rt
}

func newCorrelationsLaneRuntime(deps waveLaneBootDeps) *correlationsLaneRuntime {
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	unified := deps.unifiedAuth()
	builder := correlationsMuxBuilder(buildCorrelationsMux)
	if unified != nil {
		builder = func(getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
			return buildCorrelationsMuxWithUnified(unified, getenv, apiKey, db, graph, instruments, log)
		}
	}
	return &correlationsLaneRuntime{
		srv:            deps.Server,
		unified:        unified,
		getenv:         deps.Getenv,
		apiKey:         deps.APIKey,
		graph:          deps.Graph,
		log:            log,
		buildTelemetry: telemetryBuilder,
		buildMux:       builder,
	}
}

func wireCorrelationsWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return correlationsRuntimeFor(deps).resolve(deps.Boot)
}

func (rt *correlationsLaneRuntime) resolve(b *boot) (http.Handler, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.handler, rt.missing, rt.err = rt.build(b)
		rt.srv = nil
		rt.getenv = nil
		rt.graph = nil
		rt.log = nil
	}
	return rt.handler, rt.missing, rt.err
}

func (rt *correlationsLaneRuntime) build(b *boot) (http.Handler, []string, error) {
	if !envPresent(rt.getenv, pgpools.ReadDSNEnv) {
		return nil, []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}, nil
	}
	if err := validateProductionQueryProfile(rt.getenv, "correlations compute"); err != nil {
		return nil, nil, err
	}
	if !laneEnforcementConfigured(rt.unified, rt.apiKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	db, missing := b.pgRead()
	if len(missing) > 0 {
		return nil, missing, nil
	}
	graph, err := rt.kubernetesGraph()
	if err != nil {
		return nil, nil, err
	}
	bootDeps := waveLaneBootDeps{
		Boot:           b,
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
	mux, err := rt.buildMux(rt.getenv, rt.apiKey, db, graph, tel.instruments, rt.log)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

// kubernetesGraph returns the shared graph runner for the kubernetes
// and observability routes, or an untyped nil when the graph-read
// opt-in is absent. It runs before the reader pool opens so an invalid
// graph config refuses the boot first. The untyped nil matters: core's
// NewGraphReaders tests graph == nil, and a boxed nil runner would pass
// that check and panic on the first graph read.
func (rt *correlationsLaneRuntime) kubernetesGraph() (coreserve.GraphQuery, error) {
	if !envPresent(rt.getenv, graphread.EnvURI) {
		rt.log.Warn("correlations graph reads are unconfigured; topology and graph-bound filters answer 503",
			"missing", "graph read ("+graphread.EnvURI+")")
		return nil, nil
	}
	_, enabled, err := rt.graph.load()
	if err != nil {
		return nil, fmt.Errorf("eshu-api: correlations compute: %w", err)
	}
	var runner *graphread.QueryRunner
	if enabled {
		source, err := rt.graph.open()
		if err != nil {
			return nil, fmt.Errorf("eshu-api: correlations compute: %w", err)
		}
		if source != nil {
			runner = source.QueryRunner().WithSpanName(kubernetesGraphSpanName)
		}
	}
	if runner == nil {
		rt.log.Warn("correlations graph reads are unconfigured; topology and graph-bound filters answer 503",
			"missing", "graph read ("+graphread.EnvURI+")")
		return nil, nil
	}
	return runner, nil
}

func correlationsGateGetenv(string) string { return "" }

func buildCorrelationsMux(getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildCorrelationsMuxWithUnified(nil, getenv, apiKey, db, graph, instruments, log)
}

func buildCorrelationsMuxWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, correlationsMuxDeps(getenv, apiKey, db, graph, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("correlations library mux: %w", err)
	}
	return mux, nil
}

// correlationsMuxDeps builds the shared kubernetes and observability
// coreserve deps. graph is the kubernetes lane's runner or an untyped
// nil (kubernetesGraph); GraphBackend is pinned to Neo4j either way.
func correlationsMuxDeps(getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) coreserve.CoreServeDeps {
	return coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		GraphBackend:              correlationsGraphBackend,
		Getenv:                    correlationsGateGetenv,
		APIKey:                    apiKey,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   correlationsQueryProfile,
	}
}
