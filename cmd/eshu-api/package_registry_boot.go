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
	packageRegistryQueryProfile = coreserve.QueryProfile("production")
	packageRegistryGraphBackend = coreserve.GraphBackend("neo4j")
)

// applyPackageRegistryCompute reads the package-registry compute flag
// once at boot and wires the lane. It runs after the findings lanes
// and before the content, semantic search, Wave 2
// manifest/correlations/incident, codeowners, and compare lanes; its
// reader pool (package_registry_reader_boot.go) is the thirteenth
// primary-line term, so its joint check validates the thirteen-term
// prefix (content validates fourteen, semantic search fifteen,
// work-item evidence sixteen, service-catalog seventeen, Wave 2
// manifest eighteen, Wave 2 correlations nineteen, Wave 2 incident
// twenty, codeowners twenty-one) and the compare reader's
// twenty-two-term check is the final full-sum validation. The
// vehicle added the lane without flipping a route; all seven routes
// are now flipped through packageRegistryWaveTerminal, so with the
// flag ON the family answers locally and nothing in it forwards for
// the shared-key class.
//
//   - OFF (default): only the flag is read; nothing is built, the
//     graph source is never asked, and the family keeps its core
//     forwards byte-for-byte.
//   - ON: the shared scoped-token chain builds first (a broken
//     registry refuses the boot under this flag). With no enforcement
//     source the lane stays unmounted, one error-level line names
//     the missing source, and no graph or reader pool opens.
//   - The shared graph runtime is asked next: invalid graph config
//     refuses the boot; absent graph config logs the missing piece.
//     The reader source is asked after that, so an invalid graph
//     config refuses before any pool opens; invalid reader
//     configuration or a primary-line overflow refuses the boot, and
//     a missing piece (no DSN, a probe that did not pass) logs one
//     error-level line.
//   - The library mux builds only when BOTH the graph and the probed
//     pool are present: a mux over a nil Graph or nil DB is never
//     handed to the library. Otherwise the library stays nil and
//     every flipped route answers the lane's own local 503. The
//     graph-ready and db-ready gates record what is actually
//     present. Values are never logged.
func applyPackageRegistryCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source packageRegistryReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	on := api.PackageRegistryComputeEnabled(getenv)
	srv.WithPackageRegistryCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "package registry compute ("+api.PackageRegistryComputeEnvVar+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.PackageRegistryComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("package registry compute is on but the lane is unconfigured",
			"flag", api.PackageRegistryComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: package registry compute (%s): %w", api.PackageRegistryComputeEnvVar, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		opened, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: package registry compute (%s): %w", api.PackageRegistryComputeEnvVar, err)
		}
		if opened != nil {
			query = opened.QueryRunner()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("package registry compute is on but the graph reads are unconfigured; flipped routes answer the local 503",
			"flag", api.PackageRegistryComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	reader, missing, err := packageRegistryLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: package registry compute (%s): %w", api.PackageRegistryComputeEnvVar, err)
	}
	dbReady := len(missing) == 0
	if !dbReady {
		log.Error("package registry compute is on but the PG-legged reads are unconfigured; flipped routes answer the local 503",
			"flag", api.PackageRegistryComputeEnvVar,
			"missing", strings.Join(missing, ", "))
	}
	if graphReady && dbReady {
		mux, err := buildPackageRegistryMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, reader.DB, query, reader.Instruments, log, api.PackageRegistryComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithPackageRegistryLibrary(mux)
	}
	srv.WithPackageRegistryGraphReady(graphReady).WithPackageRegistryDBReady(dbReady)
	log.Info("package registry compute lane wired",
		"flag", api.PackageRegistryComputeEnvVar,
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
func buildPackageRegistryMuxForFlag(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildPackageRegistryMuxForFlagUnified(nil, scoped, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildPackageRegistryMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s on: package registry library mux needs both the graph source and the reader pool", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    packageRegistryGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   packageRegistryQueryProfile,
		GraphBackend:              packageRegistryGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: package registry library mux: %w", flag, err)
	}
	return mux, nil
}
