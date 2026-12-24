// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"weak"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Infra Wave 2C boot (epic #69, issues #235 resources/count, #236
// resources/inventory, #428 relationships, #429 resources/search;
// census docs/decisions/infra-census.md).
//
// Two independently memoized coreserve muxes per *boot:
//
//   - Aggregate mux (#235, #236): dual-store (the cohesive read pool +
//     shared graphread QueryRunner). Fails closed (returns missing ->
//     local 503) unless BOTH dbReady && graphReady hold, so an unready
//     PG pool never silently downgrades to a full-graph scan.
//   - Graph-only mux (#428, #429): Neo4j-only (DB: nil, Graph: shared
//     QueryRunner). Never reads any Postgres DSN or opens any
//     PostgreSQL pool. Fails closed unless graphReady holds.
//
// Both muxes pin GraphBackendNeo4j, GraphDriven: false, Profile:
// "production", ScopedTokenResolver: nil, GovernanceAudit: nil, and an
// empty Getenv allowlist (keeping ESHU_INFRA_SEARCH_KEY_READ off so
// startCoreInfraSearchKeyRead never spawns an uncanceled
// fulltext.Readiness.Watch goroutine and graphread/cypher_scan.go never
// sees CALL db.index.fulltext.queryNodes).
const (
	infraProbeRole         = "infra reader"
	infraGraphReadSpanName = "infra graph read"
	infraQueryProfile      = localquery.QueryProfile("production")
	infraGraphBackend      = localquery.GraphBackendNeo4j
)

func init() {
	registerWaveLaneWirer(api.WaveLaneInfraResourcesCount, wireInfraAggregateWaveLane)
	registerWaveLaneWirer(api.WaveLaneInfraResourcesInventory, wireInfraAggregateWaveLane)
	registerWaveLaneWirer(api.WaveLaneInfraRelationships, wireInfraGraphWaveLane)
	registerWaveLaneWirer(api.WaveLaneInfraResourcesSearch, wireInfraGraphWaveLane)
}

type infraMuxBuilder func(
	getenv func(string) string,
	apiKey string,
	db *sql.DB,
	graph localquery.GraphQuery,
	instruments *localtelemetry.Instruments,
	log *slog.Logger,
) (http.Handler, error)

// infraLaneRuntime memoizes the dual-store aggregate mux (#235/#236)
// and the Neo4j-only graph mux (#428/#429) independently per *boot,
// holding no long-lived reference to *boot or *api.Server so weak cache
// entries collect cleanly.
type infraLaneRuntime struct {
	buildMux infraMuxBuilder

	mu           sync.Mutex
	aggBuilt     bool
	aggHandler   http.Handler
	aggMissing   []string
	aggErr       error
	graphBuilt   bool
	graphHandler http.Handler
	graphMissing []string
	graphErr     error
}

var (
	infraBootMu    sync.Mutex
	infraBootCache = map[weak.Pointer[boot]]*infraLaneRuntime{}
)

func infraRuntimeFor(deps waveLaneBootDeps) *infraLaneRuntime {
	if deps.Boot == nil {
		return newInfraLaneRuntime()
	}
	wp := weak.Make(deps.Boot)
	infraBootMu.Lock()
	defer infraBootMu.Unlock()
	if rt, ok := infraBootCache[wp]; ok {
		return rt
	}
	rt := newInfraLaneRuntime()
	if unified := deps.unifiedAuth(); unified != nil {
		rt.buildMux = func(getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
			return buildInfraMuxWithUnified(unified, getenv, apiKey, db, graph, instruments, log)
		}
	}
	infraBootCache[wp] = rt
	runtime.AddCleanup(deps.Boot, func(key weak.Pointer[boot]) {
		infraBootMu.Lock()
		delete(infraBootCache, key)
		infraBootMu.Unlock()
	}, wp)
	return rt
}

func newInfraLaneRuntime() *infraLaneRuntime {
	return &infraLaneRuntime{
		buildMux: buildInfraMux,
	}
}

func wireInfraAggregateWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return infraRuntimeFor(deps).resolveAggregate(deps)
}

func wireInfraGraphWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return infraRuntimeFor(deps).resolveGraph(deps)
}

func (rt *infraLaneRuntime) resolveAggregate(deps waveLaneBootDeps) (http.Handler, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.aggBuilt {
		rt.aggBuilt = true
		rt.aggHandler, rt.aggMissing, rt.aggErr = rt.buildAggregate(deps)
	}
	return rt.aggHandler, rt.aggMissing, rt.aggErr
}

func (rt *infraLaneRuntime) resolveGraph(deps waveLaneBootDeps) (http.Handler, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.graphBuilt {
		rt.graphBuilt = true
		rt.graphHandler, rt.graphMissing, rt.graphErr = rt.buildGraph(deps)
	}
	return rt.graphHandler, rt.graphMissing, rt.graphErr
}

func validateInfraQueryProfile(getenv func(string) string) error {
	if getenv == nil {
		return nil
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return fmt.Errorf("%s=%q is unsupported; leave blank or set %q",
			g2PureQueryProfileEnv, strings.TrimSpace(profile), infraQueryProfile)
	}
	return nil
}

func openInfraGraphQuery(getenv func(string) string, graph *graphReadRuntime) (localquery.GraphQuery, bool, error) {
	if graph == nil || !envPresent(getenv, graphread.EnvURI) {
		return nil, false, nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return nil, false, err
	}
	if !enabled {
		return nil, false, nil
	}
	opened, err := graph.open()
	if err != nil {
		return nil, false, err
	}
	if opened == nil {
		return nil, false, nil
	}
	runner := opened.QueryRunner().WithSpanName(infraGraphReadSpanName)
	if runner == nil {
		return nil, false, nil
	}
	return runner, true, nil
}

func installOwnedInfraTelemetry(srv *api.Server, tel *telemetry, owned bool) {
	if !owned {
		return
	}
	if srv != nil {
		srv.WithMetricsAppender(tel.writeMetrics)
	}
	tel.installGlobals()
}

func (rt *infraLaneRuntime) buildGraph(deps waveLaneBootDeps) (http.Handler, []string, error) {
	if !envPresent(deps.Getenv, graphread.EnvURI) {
		return nil, []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	if err := validateInfraQueryProfile(deps.Getenv); err != nil {
		return nil, nil, err
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	query, graphReady, err := openInfraGraphQuery(deps.Getenv, deps.Graph)
	if err != nil {
		return nil, nil, err
	}
	if !graphReady {
		return nil, []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	installOwnedInfraTelemetry(deps.Server, tel, owned)
	mux, err := rt.buildMux(deps.Getenv, deps.APIKey, nil, query, tel.instruments, log)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func (rt *infraLaneRuntime) buildAggregate(deps waveLaneBootDeps) (http.Handler, []string, error) {
	if !envPresent(deps.Getenv, pgpools.ReadDSNEnv) && !envPresent(deps.Getenv, graphread.EnvURI) {
		return nil, []string{
			"graph read (" + graphread.EnvURI + ")",
			"reader pool (" + pgpools.ReadDSNEnv + ")",
		}, nil
	}
	if err := validateInfraQueryProfile(deps.Getenv); err != nil {
		return nil, nil, err
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	query, graphReady, err := openInfraGraphQuery(deps.Getenv, deps.Graph)
	if err != nil {
		return nil, nil, err
	}
	var missing []string
	if !graphReady {
		missing = append(missing, "graph read ("+graphread.EnvURI+")")
	}
	db, pgMiss := deps.Boot.pgRead()
	if len(pgMiss) > 0 {
		missing = append(missing, pgMiss...)
		return nil, missing, nil
	}
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	installOwnedInfraTelemetry(deps.Server, tel, owned)
	if !graphReady {
		return nil, missing, nil
	}
	mux, err := rt.buildMux(deps.Getenv, deps.APIKey, db, query, tel.instruments, log)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

// infraGateGetenv is an empty allowlist: keeping ESHU_INFRA_SEARCH_KEY_READ
// empty (alongside GraphDriven: false) ensures startCoreInfraSearchKeyRead
// never starts fulltext.Readiness.Watch and keeps #429 on the legacy
// Neo4j per-label search path accepted by graphread/cypher_scan.go.
func infraGateGetenv(string) string { return "" }

func infraMuxDeps(
	getenv func(string) string,
	apiKey string,
	db *sql.DB,
	graph localquery.GraphQuery,
	instruments *localtelemetry.Instruments,
	log *slog.Logger,
) localquery.CoreServeDeps {
	return localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    infraGateGetenv,
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   infraQueryProfile,
		GraphBackend:              infraGraphBackend,
		GraphDriven:               false,
	}
}

func buildInfraMux(
	getenv func(string) string,
	apiKey string,
	db *sql.DB,
	graph localquery.GraphQuery,
	instruments *localtelemetry.Instruments,
	log *slog.Logger,
) (http.Handler, error) {
	return buildInfraMuxWithUnified(nil, getenv, apiKey, db, graph, instruments, log)
}

func buildInfraMuxWithUnified(
	unified *unifiedAuthBoot,
	getenv func(string) string,
	apiKey string,
	db *sql.DB,
	graph localquery.GraphQuery,
	instruments *localtelemetry.Instruments,
	log *slog.Logger,
) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, infraMuxDeps(getenv, apiKey, db, graph, instruments, log))
	if err != nil {
		return nil, fmt.Errorf("infra library mux: %w", err)
	}
	return mux, nil
}
