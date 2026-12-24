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

// Codeowners boot (epic #69, issue #205, census
// docs/decisions/codeowners-census.md, Option 3A): builds the
// codeowners-specific coreserve library mux over the shared graph
// QueryRunner and the probed cohesive read pool, only when
// BOTH graphReady && dbReady hold so the boxed-nil
// ServiceCatalogCorrelationStore 500 trap in pinned serve_router.go is
// unreachable.

const (
	codeownersQueryProfile = localquery.QueryProfile("production")
	codeownersGraphBackend = localquery.GraphBackend("neo4j")
)

// applyCodeownersCompute wires the codeowners compute lane when either
// its graph URI or reader DSN is present. It runs after
// applyWaveComputeLanes (and applyCapabilitiesCompute) and before
// applyCompareCompute.
func applyCodeownersCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source codeownersReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	hasGraph := envPresent(getenv, graphread.EnvURI)
	hasDSN := envPresent(getenv, pgpools.ReadDSNEnv)
	if !hasGraph && !hasDSN {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "codeowners compute"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "codeowners")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("codeowners compute lane is unconfigured",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	var query localquery.GraphQuery
	graphReady := false
	if hasGraph {
		_, enabled, err := graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: codeowners compute: %w", err)
		}
		if enabled {
			opened, err := graph.open()
			if err != nil {
				return fmt.Errorf("eshu-api: codeowners compute: %w", err)
			}
			if opened != nil {
				query = opened.QueryRunner()
				graphReady = true
			}
		}
	}
	if !graphReady {
		log.Error("codeowners compute graph reads are unconfigured; route answers local 503",
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	var (
		reader  *codeownersReader
		missing []string
	)
	if hasDSN {
		reader, missing, err = codeownersLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: codeowners compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	dbReady := len(missing) == 0 && reader != nil
	if !dbReady {
		log.Error("codeowners compute reader pool is unconfigured; route answers local 503",
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildCodeownersMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, reader.DB, query, reader.Instruments, log, "codeowners")
		if err != nil {
			return err
		}
		srv.WithCodeownersLibrary(mux)
	}
	srv.WithCodeownersGraphReady(graphReady).WithCodeownersDBReady(dbReady)
	log.Info("codeowners compute lane wired",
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

func buildCodeownersMuxForFlag(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildCodeownersMuxForFlagUnified(nil, scoped, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildCodeownersMuxForFlagUnified(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s: codeowners library mux needs both the graph source and the reader pool", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    codeownersGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   codeownersQueryProfile,
		GraphBackend:              codeownersGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: codeowners library mux: %w", lane, err)
	}
	return mux, nil
}
