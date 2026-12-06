// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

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
	graphEntitiesQueryProfile = coreserve.QueryProfile("production")
	graphEntitiesGraphBackend = coreserve.GraphBackend("neo4j")
)

// applyGraphEntitiesCompute reads ESHU_API_GRAPH_ENTITIES_COMPUTE once
// at boot and wires the lane:
//
//   - OFF (default): only the flag is read; no mux is built, the
//     scoped-token chain and graph source are never asked, and
//     GET /api/v0/graph/entities keeps its W8b-narrow core forward
//     byte for byte.
//   - ON: the shared scoped-token chain builds first (a broken
//     registry refuses the boot under this flag). With no enforcement
//     source the lane stays unmounted, one error-level line names the
//     missing source, and no graph opens.
//   - ON with an enforcement source asks the shared graph runtime:
//     invalid graph config refuses the boot under this flag; absent
//     graph config logs the missing piece and boots degraded with
//     graphReady=false and no library mux, so the route answers the
//     dest local 503 and can never reach the pinned handler's nil-graph
//     panic.
//   - ON with the graph open builds the coreserve mux with DB: nil,
//     Graph: opened.QueryRunner().ForGraphEntitiesLane(), an empty
//     filtered Getenv allowlist, GovernanceAudit: nil, and wires
//     graphReady=true. Values are never logged.
func applyGraphEntitiesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, chains *supplyChainChainSource, log *slog.Logger) error {
	on := api.GraphEntitiesComputeEnabled(getenv)
	srv.WithGraphEntitiesCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "graph entities compute ("+api.GraphEntitiesComputeEnvVar+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.GraphEntitiesComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("graph entities compute is on but the lane is unconfigured",
			"flag", api.GraphEntitiesComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: graph entities compute (%s): %w", api.GraphEntitiesComputeEnvVar, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		opened, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: graph entities compute (%s): %w", api.GraphEntitiesComputeEnvVar, err)
		}
		if opened != nil {
			query = opened.QueryRunner().ForGraphEntitiesLane()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("graph entities compute is on but the graph reads are unconfigured; route answers the local 503",
			"flag", api.GraphEntitiesComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
		srv.WithGraphEntitiesGraphReady(false)
		log.Info("graph entities compute lane wired",
			"flag", api.GraphEntitiesComputeEnvVar,
			"graph_ready", false,
			"library", false,
			"request_budget_ms", api.GraphEntitiesRequestBudget.Milliseconds())
		return nil
	}
	mux, err := buildGraphEntitiesMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, query, log, api.GraphEntitiesComputeEnvVar)
	if err != nil {
		return err
	}
	srv.WithGraphEntitiesLibrary(mux).WithGraphEntitiesGraphReady(true)
	log.Info("graph entities compute lane wired",
		"flag", api.GraphEntitiesComputeEnvVar,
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
func buildGraphEntitiesMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, graph coreserve.GraphQuery, log *slog.Logger, flag string) (http.Handler, error) {
	if graph == nil {
		return nil, fmt.Errorf("eshu-api: %s on: graph entities library mux requires a graph runner", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     graph,
		Getenv:                    graphEntitiesGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               nil,
		Logger:                    log,
		Profile:                   graphEntitiesQueryProfile,
		GraphBackend:              graphEntitiesGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: graph entities library mux: %w", flag, err)
	}
	return mux, nil
}
