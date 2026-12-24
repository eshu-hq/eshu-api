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

	localauth "github.com/eshu-hq/eshu-api/internal/auth"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Compare environments boot (epic #69, issue #399, census
// docs/decisions/compare-census.md, Option A): builds the
// compare-specific coreserve library mux over the shared graph
// QueryRunner and the probed
// cohesive read pool, only when BOTH graphReady && dbReady hold
// so both the nil-Neo4j panic trap and the silent nil-DB downgrade trap
// in pinned CompareHandler are unreachable.

const (
	compareQueryProfile = localquery.QueryProfile("production")
	compareGraphBackend = localquery.GraphBackend("neo4j")
)

// applyCompareCompute wires the compare compute lane when either its
// graph URI or reader DSN is present. It runs after
// applyCodeownersCompute.
func applyCompareCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source compareReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	hasGraph := envPresent(getenv, graphread.EnvURI)
	hasDSN := envPresent(getenv, pgpools.ReadDSNEnv)
	if !hasGraph && !hasDSN {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "compare compute"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "compare")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("compare compute lane is unconfigured",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	var query localquery.GraphQuery
	graphReady := false
	if hasGraph {
		_, enabled, err := graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: compare compute: %w", err)
		}
		if enabled {
			opened, err := graph.open()
			if err != nil {
				return fmt.Errorf("eshu-api: compare compute: %w", err)
			}
			if opened != nil {
				query = opened.QueryRunner()
				graphReady = true
			}
		}
	}
	if !graphReady {
		log.Error("compare compute graph reads are unconfigured; route answers local 503",
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	var (
		reader  *compareReader
		missing []string
	)
	if hasDSN {
		reader, missing, err = compareLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: compare compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	dbReady := len(missing) == 0 && reader != nil
	if !dbReady {
		log.Error("compare compute reader pool is unconfigured; route answers local 503",
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildCompareMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, reader.DB, query, reader.Instruments, log, "compare")
		if err != nil {
			return err
		}
		srv.WithCompareLibrary(mux)
	}
	srv.WithCompareGraphReady(graphReady).WithCompareDBReady(dbReady)
	log.Info("compare compute lane wired",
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

func buildCompareMuxForFlag(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildCompareMuxForFlagUnified(nil, scoped, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildCompareMuxForFlagUnified(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s: compare library mux needs both the graph source and the reader pool", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    compareGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   compareQueryProfile,
		GraphBackend:              compareGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: compare library mux: %w", lane, err)
	}
	return mux, nil
}
