// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Entities boot (epic #69, issues #220 GET /api/v0/entities/{entity_id}/context
// and #408 POST /api/v0/entities/resolve; census docs/decisions/entities-census.md):
// builds the entities coreserve library mux over the shared graph QueryRunner
// derived via ForEntitiesLane (EntitiesSpanName + core's caller-deadline
// policy) and the probed cohesive read pool, ONLY when BOTH
// graphReady && dbReady hold so neither the nil-Neo4j nor the nil-DB
// degradation path is reachable.
//
// ScopedTokenResolver stays nil (shared-key carve-out behind entityReadGate;
// foreign credentials relay explicitly to core) and GovernanceAudit stays nil
// (no read-authz audit writes on the local lane).

const (
	entitiesQueryProfile = localquery.QueryProfile("production")
	entitiesGraphBackend = localquery.GraphBackendNeo4j
)

func applyEntitiesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source entityReaderSource, log *slog.Logger) error {
	return applyEntitiesComputeUnified(srv, getenv, apiKey, graph, source, nil, log)
}

func applyEntitiesComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source entityReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	hasGraph := envPresent(getenv, graphread.EnvURI)
	hasDSN := envPresent(getenv, pgpools.ReadDSNEnv)
	if !hasGraph && !hasDSN {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: entities compute: %s=%q is unsupported; leave blank or set %q",
				g2PureQueryProfileEnv, strings.TrimSpace(profile), entitiesQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("entities compute lane is unconfigured",
			"missing", "enforcement source (shared key)")
		return nil
	}
	var query localquery.GraphQuery
	graphReady := false
	if hasGraph {
		_, enabled, err := graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: entities compute: %w", err)
		}
		if enabled {
			opened, err := graph.open()
			if err != nil {
				return fmt.Errorf("eshu-api: entities compute: %w", err)
			}
			if opened != nil {
				query = opened.QueryRunner().ForEntitiesLane()
				graphReady = true
			}
		}
	}
	if !graphReady {
		log.Error("entities compute graph reads are unconfigured; routes answer local 503",
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	var (
		reader  *entityReader
		missing []string
		err     error
	)
	if hasDSN {
		reader, missing, err = entitiesLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: entities compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	dbReady := len(missing) == 0 && reader != nil
	if !dbReady {
		log.Error("entities compute reader pool is unconfigured; routes answer local 503",
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildEntitiesMuxForFlagUnified(unified, getenv, apiKey, reader.DB, query, reader.Instruments, log, "entities")
		if err != nil {
			return err
		}
		srv.WithEntitiesLibrary(mux)
	}
	srv.WithEntitiesGraphReady(graphReady).WithEntitiesDBReady(dbReady)
	log.Info("entities compute lane wired",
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

func buildEntitiesMuxForFlag(getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	return buildEntitiesMuxForFlagUnified(nil, getenv, apiKey, db, graph, instruments, log, lane)
}

func buildEntitiesMuxForFlagUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s: entities library mux needs both the graph source and the reader pool", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    entitiesGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   entitiesQueryProfile,
		GraphBackend:              entitiesGraphBackend,
		GraphDriven:               false,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: entities library mux: %w", lane, err)
	}
	return mux, nil
}
