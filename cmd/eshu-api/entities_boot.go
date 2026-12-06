// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Entities boot (epic #69, issues #220 GET /api/v0/entities/{entity_id}/context
// and #408 POST /api/v0/entities/resolve; census docs/decisions/entities-census.md):
// builds the entities coreserve library mux over the shared graph QueryRunner
// derived via ForEntitiesLane (EntitiesSpanName + core's caller-deadline
// policy) and the probed internal/entityread pool, ONLY when BOTH
// graphReady && dbReady hold so neither the nil-Neo4j nor the nil-DB
// degradation path is reachable.
//
// ScopedTokenResolver stays nil (shared-key carve-out behind entityReadGate;
// foreign credentials relay explicitly to core) and GovernanceAudit stays nil
// (no read-authz audit writes on the local lane).

const (
	entitiesQueryProfile = coreserve.QueryProfile("production")
	entitiesGraphBackend = coreserve.GraphBackendNeo4j
)

func applyEntitiesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source entityReaderSource, log *slog.Logger) error {
	return applyEntitiesComputeUnified(srv, getenv, apiKey, graph, source, nil, log)
}

func applyEntitiesComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source entityReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	on := api.EntitiesComputeEnabled(getenv)
	srv.WithEntitiesCompute(on)
	if !on {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: entities compute (%s): %s=%q is unsupported; leave blank or set %q",
				api.EntitiesComputeEnvVar, g2PureQueryProfileEnv, strings.TrimSpace(profile), entitiesQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("entities compute is on but the lane is unconfigured",
			"flag", api.EntitiesComputeEnvVar,
			"missing", "enforcement source (shared key)")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: entities compute (%s): %w", api.EntitiesComputeEnvVar, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		opened, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: entities compute (%s): %w", api.EntitiesComputeEnvVar, err)
		}
		if opened != nil {
			query = opened.QueryRunner().ForEntitiesLane()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("entities compute is on but graph reads are unconfigured; routes answer local 503",
			"flag", api.EntitiesComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	reader, missing, err := entitiesLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: entities compute (%s): %w", api.EntitiesComputeEnvVar, err)
	}
	dbReady := len(missing) == 0
	if !dbReady {
		log.Error("entities compute is on but the reader pool is unconfigured; routes answer local 503",
			"flag", api.EntitiesComputeEnvVar,
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildEntitiesMuxForFlagUnified(unified, getenv, apiKey, reader.DB, query, reader.Instruments, log, api.EntitiesComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithEntitiesLibrary(mux)
	}
	srv.WithEntitiesGraphReady(graphReady).WithEntitiesDBReady(dbReady)
	log.Info("entities compute lane wired",
		"flag", api.EntitiesComputeEnvVar,
		"graph_ready", graphReady,
		"db_ready", dbReady,
		"library", graphReady && dbReady,
		"request_budget_ms", api.EntitiesRequestBudget.Milliseconds())
	return nil
}

// entitiesGateGetenv returns an empty allowlist: the entities handlers
// read zero environment variables directly (Governance derives from the
// unfiltered getenv at the build site).
func entitiesGateGetenv() func(string) string {
	return func(string) string { return "" }
}

func buildEntitiesMuxForFlag(getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildEntitiesMuxForFlagUnified(nil, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildEntitiesMuxForFlagUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s on: entities library mux needs both the graph source and the reader pool", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    entitiesGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   entitiesQueryProfile,
		GraphBackend:              entitiesGraphBackend,
		GraphDriven:               false,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: entities library mux: %w", flag, err)
	}
	return mux, nil
}
