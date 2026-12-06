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

// Services boot (epic #69, issues #277 api-surface/endpoints, #278 context,
// #279 downstream-consumers, #281 story; census docs/decisions/services-census.md):
// builds the services-specific coreserve library mux over the shared graph
// QueryRunner and the probed
// internal/servicesread pool, only when BOTH graphReady && dbReady hold so
// neither the nil-Neo4j nor the nil-DB degradation path is reachable.
//
// ScopedTokenResolver stays nil (shared-key carve-out behind entityReadGate;
// foreign credentials relay explicitly to core) and GovernanceAudit stays nil
// (no read-authz audit writes on the local lane).

const (
	servicesQueryProfile = coreserve.QueryProfile("production")
	servicesGraphBackend = coreserve.GraphBackendNeo4j
)

// applyServicesCompute reads ESHU_API_SERVICES_COMPUTE once at boot and
// wires the lane. It runs after applyCompareCompute; its reader pool
// (services_reader_boot.go) is the twenty-third and final primary-line term.
func applyServicesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source servicesReaderSource, log *slog.Logger) error {
	return applyServicesComputeUnified(srv, getenv, apiKey, graph, source, nil, log)
}

func applyServicesComputeUnified(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source servicesReaderSource, unified *unifiedAuthBoot, log *slog.Logger) error {
	on := api.ServicesComputeEnabled(getenv)
	srv.WithServicesCompute(on)
	if !on {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: services compute (%s): %s=%q is unsupported; leave blank or set %q",
				api.ServicesComputeEnvVar, g2PureQueryProfileEnv, strings.TrimSpace(profile), servicesQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("services compute is on but the lane is unconfigured",
			"flag", api.ServicesComputeEnvVar,
			"missing", "enforcement source (shared key)")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: services compute (%s): %w", api.ServicesComputeEnvVar, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		opened, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: services compute (%s): %w", api.ServicesComputeEnvVar, err)
		}
		if opened != nil {
			query = opened.QueryRunner()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("services compute is on but graph reads are unconfigured; routes answer local 503",
			"flag", api.ServicesComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	reader, missing, err := servicesLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: services compute (%s): %w", api.ServicesComputeEnvVar, err)
	}
	dbReady := len(missing) == 0
	if !dbReady {
		log.Error("services compute is on but the reader pool is unconfigured; routes answer local 503",
			"flag", api.ServicesComputeEnvVar,
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildServicesMuxForFlagUnified(unified, getenv, apiKey, reader.DB, query, reader.Instruments, log, api.ServicesComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithServicesLibrary(mux)
	}
	srv.WithServicesGraphReady(graphReady).WithServicesDBReady(dbReady)
	log.Info("services compute lane wired",
		"flag", api.ServicesComputeEnvVar,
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

func buildServicesMuxForFlag(getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildServicesMuxForFlagUnified(nil, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildServicesMuxForFlagUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s on: services library mux needs both the graph source and the reader pool", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    servicesGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   servicesQueryProfile,
		GraphBackend:              servicesGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: services library mux: %w", flag, err)
	}
	return mux, nil
}
