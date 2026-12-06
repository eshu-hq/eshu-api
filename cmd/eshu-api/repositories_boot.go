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

// Repositories boot (epic #69, repositories wave L0, census
// docs/decisions/repositories-census.md). This is the
// repositories-specific mux builder: buildImpactMuxForFlag stays
// untouched — it is the impact lane's builder — and the
// repositories lane builds its own mux over the same
// NewCoreServeMux with the repositories reader pool as DB. The
// lanes share one scoped-token chain through the boot's
// supplyChainChainSource, so they judge credentials identically;
// GovernanceAudit stays nil here, so the local lane appends no
// read-authz audit rows. The graph adapter is the shared
// graphread runtime both lanes already open (no second driver,
// no second slots semaphore); the compile-time proof that the
// QueryRunner satisfies the coreserve graph port lives in
// cmd/eshu-api/impact_boot.go, so this file does not redeclare
// it.

// Pin deployment values for the repositories mux, set explicitly
// (no dest precedent sets them today; census "Vehicle").
const (
	repositoriesQueryProfile = coreserve.QueryProfile("production")
	repositoriesGraphBackend = coreserve.GraphBackend("neo4j")
)

// applyRepositoriesCompute reads the repositories and catalog compute
// flags once at boot and wires the shared lane. It runs after the
// impact reader, before the findings, package-registry, content,
// semantic search, work-item evidence, service-catalog, Wave 2
// manifest/correlations/incident, codeowners, and compare readers; its
// reader pool (repositories_reader_boot.go) joins the primary line as
// the eleventh of twenty-two terms, so this lane's joint check
// validates its eleven-term prefix (the compare lane's twenty-two-term
// check is the final full-sum validation).
//
//   - Both OFF (default): only the two flags are read; no mux is
//     built, the graph source and reader pool are never asked, and
//     both families keep their core forwards byte-for-byte.
//   - Either ON: srv.WithRepositoriesCompute and srv.WithCatalogCompute
//     are set independently, and the shared scoped-token chain builds
//     first (a broken registry refuses the boot under the ON flag(s)).
//     With no enforcement source the lane stays unmounted — an
//     unenforced library mux would answer anonymously (dev mode) — one
//     error-level line names the missing source, and no graph or reader
//     pool opens.
//   - ON with an enforcement source asks the shared graph
//     runtime: invalid graph config refuses the boot (unless an
//     earlier ON lane already refused); absent graph config logs
//     the missing piece and the mux builds store-free, so the
//     flipped routes answer the local 503, never the relay. With
//     the graph open, the mux builds over its QueryRunner.
//   - DB is the repositories reader's own probed pool: source is
//     asked only here, after the graph check, so an invalid
//     graph config refuses before any pool opens. Invalid
//     reader configuration or a primary-line overflow refuses
//     the boot. With a missing piece (no reader DSN, a probe
//     that did not pass) one error-level line names it and the
//     mux builds with no DB: graph-only flipped routes serve
//     locally while PG-legged routes (including catalog) answer the
//     local 503 at the seam, never the relay. With the reader, the mux
//     builds over its pool and PG legs serve. No lane rides another
//     lane's role. Values are never logged.
func applyRepositoriesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source repositoriesReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	repoOn := api.RepositoriesComputeEnabled(getenv)
	catalogOn := api.CatalogComputeEnabled(getenv)
	srv.WithRepositoriesCompute(repoOn).WithCatalogCompute(catalogOn)
	if !repoOn && !catalogOn {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	flag := repositoriesFlagLabel(repoOn, catalogOn)
	if err := validateProductionQueryProfile(getenv, "repositories compute ("+flag+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, flag)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("repositories compute is on but the lane is unconfigured",
			"flag", flag,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: repositories compute (%s): %w", flag, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		source, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: repositories compute (%s): %w", flag, err)
		}
		if source != nil {
			query = source.QueryRunner()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("repositories compute is on but the graph reads are unconfigured; flipped routes answer the local 503",
			"flag", flag,
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	reader, missing, err := repositoriesLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: repositories compute (%s): %w", flag, err)
	}
	var db *sql.DB
	var instruments *coreserve.Instruments
	if len(missing) > 0 {
		log.Error("repositories compute is on but the PG-legged reads are unconfigured; graph-only flipped routes still serve locally",
			"flag", flag,
			"missing", strings.Join(missing, ", "))
	} else {
		db, instruments = reader.DB, reader.Instruments
	}
	mux, err := buildRepositoriesMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, db, query, instruments, log, flag)
	if err != nil {
		return err
	}
	srv.WithRepositoriesLibrary(mux).WithRepositoriesGraphReady(graphReady).WithRepositoriesDBReady(len(missing) == 0)
	log.Info("repositories compute lane wired",
		"flag", flag,
		"graph_ready", graphReady,
		"db_ready", len(missing) == 0,
		"request_budget_ms", api.RepositoriesRequestBudget.Milliseconds())
	return nil
}

// repositoriesFlagLabel names the active flag(s) in errors and logs.
func repositoriesFlagLabel(repoOn, catalogOn bool) string {
	switch {
	case repoOn && catalogOn:
		return api.RepositoriesComputeEnvVar + "," + api.CatalogComputeEnvVar
	case catalogOn:
		return api.CatalogComputeEnvVar
	default:
		return api.RepositoriesComputeEnvVar
	}
}

// repositoriesGateGetenv is the getenv the repositories mux may
// mirror from dest's own environment. The L0 set is empty — it
// reads no source at all: the pinned repositories handlers read
// no environment directly (census), and everything else the mux
// needs is passed explicitly (Governance derives from the
// unfiltered getenv at the build site, as on the supply lane).
// Later leaves census their keys here — never the whole
// environment.
func repositoriesGateGetenv() func(string) string {
	return func(string) string { return "" }
}

// buildRepositoriesMuxForFlagUnified builds the repositories-specific
// coreserve mux: Graph is the shared graphread QueryRunner (nil
// on the missing-graph build, whose flipped routes the seam
// keeps on the local 503), DB the probed repositories reader
// pool (nil on the missing-reader build, whose PG-legged routes
// the seam keeps on the local 503), Profile and GraphBackend the
// pin deployment values, GovernanceAudit populated by unified auth when enabled.
func buildRepositoriesMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    repositoriesGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   repositoriesQueryProfile,
		GraphBackend:              repositoriesGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: repositories library mux: %w", flag, err)
	}
	return mux, nil
}
