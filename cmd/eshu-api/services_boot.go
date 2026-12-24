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

// Services boot (epic #69, issues #277 api-surface/endpoints, #278 context,
// #279 downstream-consumers, #281 story; census docs/decisions/services-census.md):
// builds the services-specific coreserve library mux over the shared graph
// QueryRunner and the probed
// cohesive read pool, only when BOTH graphReady && dbReady hold so
// neither the nil-Neo4j nor the nil-DB degradation path is reachable.
//
// ScopedTokenResolver stays nil (shared-key carve-out behind entityReadGate;
// foreign credentials relay explicitly to core) and GovernanceAudit stays nil
// (no read-authz audit writes on the local lane).

const (
	servicesQueryProfile = localquery.QueryProfile("production")
	servicesGraphBackend = localquery.GraphBackendNeo4j
)

// applyServicesCompute wires the services lane when either its graph
// URI or reader DSN is present.
func applyServicesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source servicesReaderSource, log *slog.Logger) error {
	return applyServicesComputeUnified(srv, getenv, apiKey, graph, source, nil, log)
}

func applyServicesComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source servicesReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	hasGraph := envPresent(getenv, graphread.EnvURI)
	hasDSN := envPresent(getenv, pgpools.ReadDSNEnv)
	if !hasGraph && !hasDSN {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: services compute: %s=%q is unsupported; leave blank or set %q",
				g2PureQueryProfileEnv, strings.TrimSpace(profile), servicesQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("services compute lane is unconfigured",
			"missing", "enforcement source (shared key)")
		return nil
	}
	var query localquery.GraphQuery
	graphReady := false
	if hasGraph {
		_, enabled, err := graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: services compute: %w", err)
		}
		if enabled {
			opened, err := graph.open()
			if err != nil {
				return fmt.Errorf("eshu-api: services compute: %w", err)
			}
			if opened != nil {
				query = opened.QueryRunner()
				graphReady = true
			}
		}
	}
	if !graphReady {
		log.Error("services compute graph reads are unconfigured; routes answer local 503",
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	var (
		reader  *servicesReader
		missing []string
		err     error
	)
	if hasDSN {
		reader, missing, err = servicesLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: services compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	dbReady := len(missing) == 0 && reader != nil
	if !dbReady {
		log.Error("services compute reader pool is unconfigured; routes answer local 503",
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildServicesMuxForFlagUnified(unified, getenv, apiKey, reader.DB, query, reader.Instruments, log, "services")
		if err != nil {
			return err
		}
		srv.WithServicesLibrary(mux)
	}
	srv.WithServicesGraphReady(graphReady).WithServicesDBReady(dbReady)
	log.Info("services compute lane wired",
		"graph_ready", graphReady,
		"db_ready", dbReady,
		"library", graphReady && dbReady,
		"request_budget_ms", api.ServicesRequestBudget.Milliseconds())
	return nil
}

// servicesGateGetenv returns an empty allowlist: the four pinned Wave 1
// services handlers read zero environment variables directly (Governance
// derives from the unfiltered getenv at the build site).
func servicesGateGetenv() func(string) string {
	return func(string) string { return "" }
}

func buildServicesMuxForFlag(getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildServicesMuxForFlagUnified(nil, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildServicesMuxForFlagUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s: services library mux needs both the graph source and the reader pool", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    servicesGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   servicesQueryProfile,
		GraphBackend:              servicesGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: services library mux: %w", lane, err)
	}
	return mux, nil
}
