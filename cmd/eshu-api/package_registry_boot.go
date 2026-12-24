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

// Package-registry boot (epic #69, issues #248-#254, census
// docs/decisions/package-registry-census.md). This is the
// package-registry-specific mux builder, modeled on
// applyRepositoriesCompute: the lane builds its own mux over
// NewCoreServeMux with the shared graph source and the
// package-registry reader pool as DB. The lanes share one
// scoped-token chain through the boot's supplyChainChainSource;
// GovernanceAudit stays nil, so the local lane appends no
// read-authz audit rows.

// Pin deployment values for the package-registry mux, the same
// production/neo4j pair every sibling lane sets explicitly.
const (
	packageRegistryQueryProfile = localquery.QueryProfile("production")
	packageRegistryGraphBackend = localquery.GraphBackend("neo4j")
)

// applyPackageRegistryCompute wires the package-registry compute lane
// when either its graph URI or reader DSN is present. It runs after the
// findings lanes and before content, semantic search, work-item evidence,
// service-catalog, Wave 2 manifest/correlations/incident, codeowners,
// and compare lanes.
func applyPackageRegistryCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source packageRegistryReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	hasGraph := envPresent(getenv, graphread.EnvURI)
	hasDSN := envPresent(getenv, pgpools.ReadDSNEnv)
	if !hasGraph && !hasDSN {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "package registry compute"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "package-registry")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("package registry compute lane is unconfigured",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	var query localquery.GraphQuery
	graphReady := false
	if hasGraph {
		_, enabled, err := graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: package registry compute: %w", err)
		}
		if enabled {
			opened, err := graph.open()
			if err != nil {
				return fmt.Errorf("eshu-api: package registry compute: %w", err)
			}
			if opened != nil {
				query = opened.QueryRunner()
				graphReady = true
			}
		}
	}
	if !graphReady {
		log.Error("package registry compute graph reads are unconfigured; routes answer the local 503",
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	var (
		reader  *packageRegistryReader
		missing []string
	)
	if hasDSN {
		reader, missing, err = packageRegistryLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: package registry compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	dbReady := len(missing) == 0 && reader != nil
	if !dbReady {
		log.Error("package registry compute PG-legged reads are unconfigured; routes answer the local 503",
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildPackageRegistryMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, reader.DB, query, reader.Instruments, log, "package-registry")
		if err != nil {
			return err
		}
		srv.WithPackageRegistryLibrary(mux)
	}
	srv.WithPackageRegistryGraphReady(graphReady).WithPackageRegistryDBReady(dbReady)
	log.Info("package registry compute lane wired",
		"graph_ready", graphReady,
		"db_ready", dbReady,
		"library", graphReady && dbReady,
		"request_budget_ms", api.PackageRegistryRequestBudget.Milliseconds())
	return nil
}

// packageRegistryGateGetenv is the getenv the package-registry mux
// may mirror from dest's own environment. The set is empty: the
// pinned package-registry handlers read no environment directly
// (census), and everything else the mux needs is passed explicitly.
// Later leaves census their keys here — never the whole environment.
func packageRegistryGateGetenv() func(string) string {
	return func(string) string { return "" }
}

// buildPackageRegistryMuxForFlag builds the package-registry-specific
// coreserve mux: Graph is the shared graphread QueryRunner, DB the
// probed package-registry reader pool, Profile and GraphBackend the
// pin deployment values, GovernanceAudit explicitly nil. Both Graph
// and DB must be present; the caller refuses to build otherwise.
// flag names the lane in a build refusal.
func buildPackageRegistryMuxForFlag(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildPackageRegistryMuxForFlagUnified(nil, scoped, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildPackageRegistryMuxForFlagUnified(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s: package registry library mux needs both the graph source and the reader pool", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    packageRegistryGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   packageRegistryQueryProfile,
		GraphBackend:              packageRegistryGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: package registry library mux: %w", lane, err)
	}
	return mux, nil
}
