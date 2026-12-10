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
	"runtime"
	"strings"
	"sync"
	"time"
	"weak"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/correlationsread"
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
	// graphread QueryRunner when the kubernetes lane is ON.
	kubernetesGraphSpanName = "kubernetes graph read"
	// observabilityGraphSpanName is the store span recorded on the shared
	// graphread QueryRunner when only the observability lane is ON.
	observabilityGraphSpanName = "observability graph read"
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

	probe          func(context.Context, *sql.DB) (correlationsread.Report, error)
	open           func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error)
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
		probe:          correlationsread.Probe,
		open:           correlationsread.Open,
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
	if err := validateProductionQueryProfile(rt.getenv, "correlations compute"); err != nil {
		return nil, nil, err
	}
	if !laneEnforcementConfigured(rt.unified, rt.apiKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	cfg, err := correlationsread.LoadConfig(rt.getenv)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Configured() {
		return nil, []string{"reader pool (" + correlationsread.DSNEnv + ")"}, nil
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
	total, err := bootDeps.reservePrimaryLinePool(correlationsProbeRole, cfg.MaxConns())
	if err != nil {
		return nil, nil, err
	}
	rt.log.Info("correlations reader pool configured",
		"per_replica_conns", cfg.MaxConns(),
		"primary_line_total", total)
	tel, owned, err := bootDeps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	countFailure, err := tel.providers.RegisterConnectFailures(correlationsread.PoolName, correlationsread.ConnectReasons())
	if err != nil {
		return nil, nil, err
	}
	log := rt.log
	db, err := rt.open(cfg, correlationsread.OpenOptions{
		Connector:        func(inner driver.Connector) driver.Connector { return coreserve.NewBoundedConnector(inner, log) },
		OnConnectFailure: countFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	if b != nil {
		b.opened(correlationsReadPoolCloser, func(context.Context) { _ = db.Close() })
	}
	if err := tel.providers.RegisterDBStats(correlationsread.PoolName, db); err != nil {
		return nil, nil, err
	}
	if owned {
		if rt.srv != nil {
			rt.srv.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	if missing := probeCorrelationsRole(context.Background(), rt.probe, rt.log, db); len(missing) > 0 {
		return nil, missing, nil
	}
	mux, err := rt.buildMux(rt.getenv, rt.apiKey, db, graph, tel.instruments, rt.log)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

// kubernetesGraph returns the shared graph runner for the kubernetes
// and observability routes, or an untyped nil when both flags are OFF
// or the graph-read opt-in is absent. It runs before the reader pool
// opens so an invalid graph config refuses the boot first. The untyped
// nil matters: core's NewGraphReaders tests graph == nil, and a boxed
// nil runner would pass that check and panic on the first graph read.
func (rt *correlationsLaneRuntime) kubernetesGraph() (coreserve.GraphQuery, error) {
	k8sOn := api.WaveComputeEnabled(api.WaveLaneKubernetes, rt.getenv)
	obsOn := api.WaveComputeEnabled(api.WaveLaneObservability, rt.getenv)
	if !k8sOn && !obsOn {
		return nil, nil
	}
	flag := api.KubernetesComputeEnvVar
	spanName := kubernetesGraphSpanName
	if !k8sOn {
		flag = api.ObservabilityComputeEnvVar
		spanName = observabilityGraphSpanName
	}
	_, enabled, err := rt.graph.load()
	if err != nil {
		return nil, fmt.Errorf("eshu-api: correlations compute (%s): %w", flag, err)
	}
	var runner *graphread.QueryRunner
	if enabled {
		source, err := rt.graph.open()
		if err != nil {
			return nil, fmt.Errorf("eshu-api: correlations compute (%s): %w", flag, err)
		}
		if source != nil {
			runner = source.QueryRunner().WithSpanName(spanName)
		}
	}
	if runner == nil {
		rt.log.Warn("correlations graph reads are unconfigured; topology and graph-bound filters answer 503",
			"flag", flag,
			"missing", "graph read ("+graphread.EnvURI+")")
		return nil, nil
	}
	return runner, nil
}

func probeCorrelationsRole(ctx context.Context, probe func(context.Context, *sql.DB) (correlationsread.Report, error), log *slog.Logger, db *sql.DB) []string {
	ctx, cancel := context.WithTimeout(ctx, adminMutationProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db)
	elapsed := time.Since(start)
	if err != nil {
		reason := supplyProbeReason(err)
		log.Warn("correlations schema probe failed",
			"role", correlationsProbeRole, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", correlationsProbeRole, reason)}
	}
	attrs := []any{
		"role", correlationsProbeRole, "verdict", string(report.Verdict),
		"missing", len(report.Missing),
		"duration_ms", elapsed.Milliseconds(),
	}
	if report.Verdict == correlationsread.VerdictCompatible {
		log.Info("correlations schema probe passed", attrs...)
		return nil
	}
	log.Warn("correlations schema probe did not pass; correlations reads left unconfigured", attrs...)
	return []string{fmt.Sprintf("schema probe for the %s role: %s (missing: %s)",
		correlationsProbeRole, report.Verdict, strings.Join(report.Missing, ", "))}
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
