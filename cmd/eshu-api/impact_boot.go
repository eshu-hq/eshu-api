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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Impact boot (epic #69, L3 vehicle + #415 pilot, L5-head reader;
// census docs/decisions/impact-census.md, arbiter ruling Q2/Q3). This is
// the impact-specific mux builder: buildSupplyChainMuxForFlag
// stays untouched and still Graph:nil — the supply-chain read
// and suppression mux surfaces must never silently gain a graph.
// The three muxes share one scoped-token chain through the
// boot's supplyChainChainSource, so they judge credentials
// identically; GovernanceAudit stays nil here, so the local lane
// appends no read-authz audit rows.

// Compile-time proof the graphread QueryRunner satisfies the
// coreserve graph port. It lives here, not in internal/graphread,
// so graphread never imports coreserve (see query_runner.go).
var _ coreserve.GraphQuery = (*graphread.QueryRunner)(nil)

// Pin deployment values for the impact mux, set explicitly (no
// dest precedent sets them today; census "Vehicle").
const (
	impactQueryProfile = coreserve.QueryProfile("production")
	impactGraphBackend = coreserve.GraphBackend("neo4j")
)

// applyImpactCompute reads the impact compute flag once at boot
// and wires the lane. It runs after the status reader, before
// localAuth; its reader pool (impact_reader_boot.go) joins the
// primary line as the tenth term, so this lane's joint check
// validates its ten-term prefix (the status lane's nine-term
// check becomes a prefix).
//
//   - OFF (default): only the flag is read; no mux is built, the
//     graph source is never asked, and the family keeps its core
//     forwards byte-for-byte.
//   - ON: the shared scoped-token chain builds first (a broken
//     registry refuses the boot under this flag). With no
//     enforcement source the lane stays unmounted — an
//     unenforced library mux would answer anonymously (dev
//     mode) — one error-level line names the missing source,
//     and no graph or reader pool opens.
//   - ON with an enforcement source asks the shared graph
//     runtime: invalid graph config refuses the boot under this
//     flag (unless an earlier ON lane already refused); absent
//     graph config logs the missing piece and the mux builds
//     store-free, so the flipped graph-only route answers the
//     local 503, never the relay. With the graph open, the mux
//     builds over its QueryRunner.
//   - DB is the impact reader's own probed pool (ruling Q2.4):
//     source is asked only here, after the graph check, so an
//     invalid graph config refuses before any pool opens.
//     Invalid reader configuration or a primary-line overflow
//     refuses the boot. With a missing piece (no reader DSN, a
//     probe that did not pass) one error-level line names it
//     and the mux builds with no DB: graph-only routes serve
//     locally while PG-legged routes answer the local 503 at
//     the seam, never the relay. With the reader, the mux
//     builds over its pool and PG legs serve. The borrowed
//     supply handle of the pilot era is gone: no lane rides
//     another lane's role. Values are never logged.
func applyImpactCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source impactReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	hasGraph := envPresent(getenv, graphread.EnvURI)
	hasDSN := envPresent(getenv, pgpools.ReadDSNEnv)
	if !hasGraph && !hasDSN {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "impact compute"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "impact")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("impact compute lane is unconfigured",
			"lane", "impact",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	var query coreserve.GraphQuery
	graphReady := false
	if hasGraph {
		_, enabled, err := graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: impact compute: %w", err)
		}
		if enabled {
			graphSrc, err := graph.open()
			if err != nil {
				return fmt.Errorf("eshu-api: impact compute: %w", err)
			}
			if graphSrc != nil {
				query = graphSrc.QueryRunner()
				graphReady = true
			}
		}
	}
	if !graphReady {
		log.Error("impact graph reads are unconfigured; routes answer the local 503",
			"lane", "impact",
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	var (
		reader  *impactReader
		missing []string
	)
	if hasDSN {
		reader, missing, err = impactLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: impact compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	var db *sql.DB
	var instruments *coreserve.Instruments
	if len(missing) > 0 {
		log.Error("impact PG-legged reads are unconfigured; graph-only routes still serve locally",
			"lane", "impact",
			"missing", strings.Join(missing, ", "))
	} else {
		db, instruments = reader.DB, reader.Instruments
	}
	mux, err := buildImpactMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, db, query, instruments, log, "impact")
	if err != nil {
		return err
	}
	srv.WithImpactLibrary(mux).WithImpactGraphReady(graphReady).WithImpactDBReady(len(missing) == 0)
	log.Info("impact compute lane wired",
		"lane", "impact",
		"graph_ready", graphReady,
		"db_ready", len(missing) == 0,
		"request_budget_ms", api.ImpactRequestBudget.Milliseconds())
	return nil
}

// impactGateGetenv is the getenv the impact mux may mirror
// from dest's own environment. The pilot set is empty — it
// reads no source at all: the pinned impact handlers read no
// environment directly (census), and everything else the mux
// needs is passed explicitly (Governance derives from the
// unfiltered getenv at the build site, as on the supply
// lane). Later leaves census their keys here — never the
// whole environment.
func impactGateGetenv() func(string) string {
	return func(string) string { return "" }
}

// buildImpactMuxForFlagUnified builds the impact-specific coreserve mux:
// Graph is the shared graphread QueryRunner (nil on the
// missing-graph build, whose flipped routes the seam keeps on
// the local 503), DB the probed impact reader pool (nil on the
// missing-reader build, whose PG-legged routes the seam keeps
// on the local 503), Profile and GraphBackend the pin
// deployment values, GovernanceAudit populated by unified auth when enabled.
func buildImpactMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    impactGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   impactQueryProfile,
		GraphBackend:              impactGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: impact library mux: %w", flag, err)
	}
	return mux, nil
}
