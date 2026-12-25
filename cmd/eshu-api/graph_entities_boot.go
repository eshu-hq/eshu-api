// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"

	localauth "github.com/eshu-hq/eshu-api/internal/auth"
	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Graph-entities boot (epic #69, issue #229; census
// docs/decisions/graph-entities-census.md). GET /api/v0/graph/entities
// is Neo4j-only: zero PostgreSQL queries, zero PG poolbudget delta,
// zero writes, and zero GovernanceAudit rows. It reuses the boot's
// shared graphReadRuntime (one driver, one slots semaphore) through
// ForGraphEntitiesLane (graphread.GraphEntitiesSpanName + core's
// caller-deadline policy) and shares the boot's scoped-token chain
// through supplyChainChainSource.

// Pin deployment values for the graph-entities mux, matching every
// sibling coreserve lane.
const (
	graphEntitiesQueryProfile = localquery.QueryProfile("production")
	graphEntitiesGraphBackend = localquery.GraphBackend("neo4j")
)

// applyGraphEntitiesCompute wires the graph-entities lane when
// ESHU_API_GRAPH_READ_URI is present:
//
//   - Absent graph URI: returns cleanly without touching graph config;
//     GET /api/v0/graph/entities answers the local 503.
//   - Present graph URI: validates production query profile and builds
//     the shared scoped-token chain first (a broken registry refuses
//     boot). With no enforcement source the lane stays unmounted, one
//     error-level line names the missing source, and no graph opens.
//   - Invalid graph config refuses boot; an unopened graph degrades
//     cleanly to graphReady=false with no library mux so the route
//     answers local 503 and never hits the pinned handler's nil-graph
//     panic. With the graph open, builds the coreserve mux with DB: nil,
//     Graph: opened.QueryRunner().ForGraphEntitiesLane(), an empty
//     filtered Getenv allowlist, GovernanceAudit: nil, and wires
//     graphReady=true. Values are never logged.
func applyGraphEntitiesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, chains *supplyChainChainSource, log *slog.Logger) error {
	if !envPresent(getenv, graphread.EnvURI) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "graph entities compute"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "graph-entities")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("graph entities compute lane is unconfigured",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	if _, _, err := graph.load(); err != nil {
		return fmt.Errorf("eshu-api: graph entities compute: %w", err)
	}
	opened, err := graph.open()
	if err != nil {
		return fmt.Errorf("eshu-api: graph entities compute: %w", err)
	}
	mux, err := buildGraphEntitiesMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, opened.QueryRunner().ForGraphEntitiesLane(), log, "graph-entities")
	if err != nil {
		return err
	}
	srv.WithGraphEntitiesLibrary(mux).WithGraphEntitiesGraphReady(true)
	log.Info("graph entities compute lane wired",
		"graph_ready", true,
		"library", true,
		"request_budget_ms", api.GraphEntitiesRequestBudget.Milliseconds())
	return nil
}

// graphEntitiesGateGetenv is the filtered empty allowlist the
// graph-entities mux receives: the pinned GraphEntityInventoryHandler
// reads no environment keys (census "Environment keys"), and passing
// an explicit empty function instead of nil prevents BuildCoreRouter
// helpers from falling back to os.Getenv.
func graphEntitiesGateGetenv() func(string) string {
	return func(string) string { return "" }
}

// buildGraphEntitiesMuxForFlagUnified builds the Neo4j-only coreserve mux
// for GET /api/v0/graph/entities: DB is nil (zero PG), Graph is the
// non-nil shared graphread QueryRunner derived for this lane, Getenv
// is an empty allowlist, Profile and GraphBackend are the pinned
// deployment values, and GovernanceAudit defaults to nil unless unified
// auth populates it.
func buildGraphEntitiesMuxForFlagUnified(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, graph localquery.GraphQuery, log *slog.Logger, lane string) (http.Handler, error) {
	if graph == nil {
		return nil, fmt.Errorf("eshu-api: %s: graph entities library mux requires a graph runner", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        nil,
		Graph:                     graph,
		Getenv:                    graphEntitiesGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               nil,
		Logger:                    log,
		Profile:                   graphEntitiesQueryProfile,
		GraphBackend:              graphEntitiesGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: graph entities library mux: %w", lane, err)
	}
	return mux, nil
}
