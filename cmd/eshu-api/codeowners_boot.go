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

// Codeowners boot (epic #69, issue #205, census
// docs/decisions/codeowners-census.md, Option 3A): builds the
// codeowners-specific coreserve library mux over the shared graph
// QueryRunner and the probed internal/codeownersread pool, only when
// BOTH graphReady && dbReady hold so the boxed-nil
// ServiceCatalogCorrelationStore 500 trap in pinned serve_router.go is
// unreachable.

const (
	codeownersQueryProfile = coreserve.QueryProfile("production")
	codeownersGraphBackend = coreserve.GraphBackend("neo4j")
)

// applyCodeownersCompute reads ESHU_API_CODEOWNERS_COMPUTE once at
// boot and wires the lane. It runs after applyWaveComputeLanes (and
// applyCapabilitiesCompute) and before applyCompareCompute; its reader
// pool (codeowners_reader_boot.go) is the twenty-first primary-line term
// (ahead of the twenty-second and final compare reader term).
func applyCodeownersCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source codeownersReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	on := api.CodeownersComputeEnabled(getenv)
	srv.WithCodeownersCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "codeowners compute ("+api.CodeownersComputeEnvVar+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.CodeownersComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("codeowners compute is on but the lane is unconfigured",
			"flag", api.CodeownersComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: codeowners compute (%s): %w", api.CodeownersComputeEnvVar, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		opened, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: codeowners compute (%s): %w", api.CodeownersComputeEnvVar, err)
		}
		if opened != nil {
			query = opened.QueryRunner()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("codeowners compute is on but graph reads are unconfigured; route answers local 503",
			"flag", api.CodeownersComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	reader, missing, err := codeownersLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: codeowners compute (%s): %w", api.CodeownersComputeEnvVar, err)
	}
	dbReady := len(missing) == 0
	if !dbReady {
		log.Error("codeowners compute is on but the reader pool is unconfigured; route answers local 503",
			"flag", api.CodeownersComputeEnvVar,
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildCodeownersMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, reader.DB, query, reader.Instruments, log, api.CodeownersComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithCodeownersLibrary(mux)
	}
	srv.WithCodeownersGraphReady(graphReady).WithCodeownersDBReady(dbReady)
	log.Info("codeowners compute lane wired",
		"flag", api.CodeownersComputeEnvVar,
		"graph_ready", graphReady,
		"db_ready", dbReady,
		"library", graphReady && dbReady,
		"request_budget_ms", api.CodeownersRequestBudget.Milliseconds())
	return nil
}

// codeownersGateGetenv returns an empty allowlist: the pinned
// CodeownersOwnershipHandler reads zero environment variables.
func codeownersGateGetenv() func(string) string {
	return func(string) string { return "" }
}

func buildCodeownersMuxForFlag(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildCodeownersMuxForFlagUnified(nil, scoped, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildCodeownersMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s on: codeowners library mux needs both the graph source and the reader pool", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    codeownersGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   codeownersQueryProfile,
		GraphBackend:              codeownersGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: codeowners library mux: %w", flag, err)
	}
	return mux, nil
}
