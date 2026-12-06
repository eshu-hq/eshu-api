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

// Compare environments boot (epic #69, issue #399, census
// docs/decisions/compare-census.md, Option A): builds the
// compare-specific coreserve library mux over the shared graph
// QueryRunner and the probed
// internal/compareread pool, only when BOTH graphReady && dbReady hold
// so both the nil-Neo4j panic trap and the silent nil-DB downgrade trap
// in pinned CompareHandler are unreachable.

const (
	compareQueryProfile = coreserve.QueryProfile("production")
	compareGraphBackend = coreserve.GraphBackend("neo4j")
)

// applyCompareCompute reads ESHU_API_COMPARE_COMPUTE once at boot and
// wires the lane. It runs after applyCodeownersCompute; its reader
// pool (compare_reader_boot.go) is the twenty-second and final
// primary-line term.
func applyCompareCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source compareReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	on := api.CompareComputeEnabled(getenv)
	srv.WithCompareCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "compare compute ("+api.CompareComputeEnvVar+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.CompareComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("compare compute is on but the lane is unconfigured",
			"flag", api.CompareComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: compare compute (%s): %w", api.CompareComputeEnvVar, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		opened, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: compare compute (%s): %w", api.CompareComputeEnvVar, err)
		}
		if opened != nil {
			query = opened.QueryRunner()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("compare compute is on but graph reads are unconfigured; route answers local 503",
			"flag", api.CompareComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	reader, missing, err := compareLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: compare compute (%s): %w", api.CompareComputeEnvVar, err)
	}
	dbReady := len(missing) == 0
	if !dbReady {
		log.Error("compare compute is on but the reader pool is unconfigured; route answers local 503",
			"flag", api.CompareComputeEnvVar,
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildCompareMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, reader.DB, query, reader.Instruments, log, api.CompareComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithCompareLibrary(mux)
	}
	srv.WithCompareGraphReady(graphReady).WithCompareDBReady(dbReady)
	log.Info("compare compute lane wired",
		"flag", api.CompareComputeEnvVar,
		"graph_ready", graphReady,
		"db_ready", dbReady,
		"library", graphReady && dbReady,
		"request_budget_ms", api.CompareRequestBudget.Milliseconds())
	return nil
}

// compareGateGetenv returns an empty allowlist: the pinned
// CompareHandler reads zero environment variables.
func compareGateGetenv() func(string) string {
	return func(string) string { return "" }
}

func buildCompareMuxForFlag(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildCompareMuxForFlagUnified(nil, scoped, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildCompareMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s on: compare library mux needs both the graph source and the reader pool", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    compareGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   compareQueryProfile,
		GraphBackend:              compareGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: compare library mux: %w", flag, err)
	}
	return mux, nil
}
