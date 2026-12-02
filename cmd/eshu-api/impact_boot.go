// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Impact boot (epic #69, L3 vehicle + #415 pilot; census
// docs/decisions/impact-census.md, arbiter ruling Q2/Q3). This is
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
// and wires the lane. It runs after the code-flow reader, before
// localAuth, as the new last reader step; it opens no PG pool
// (no poolbudget term joins in this PR — Bolt demand is not on
// the primary line, and the borrowed handle opens nothing).
//
//   - OFF (default): only the flag is read; no mux is built, the
//     graph source is never asked, and the family keeps its core
//     forwards byte-for-byte.
//   - ON: the shared scoped-token chain builds first (a broken
//     registry refuses the boot under this flag). With no
//     enforcement source the lane stays unmounted — an
//     unenforced library mux would answer anonymously (dev
//     mode) — one error-level line names the missing source,
//     and no graph opens.
//   - ON with an enforcement source asks the shared graph
//     runtime: invalid graph config refuses the boot under this
//     flag (unless an earlier ON lane already refused); absent
//     graph config logs the missing piece and the mux builds
//     store-free, so the flipped graph-only route answers the
//     local 503, never the relay. With the graph open, the mux
//     builds over its QueryRunner and the pilot serves locally.
//   - DB is borrowed-or-nil (ruling Q2.1): the supply reader's
//     DB iff that reader was already built and probed ready in
//     this boot, else nil. This step never calls the supply
//     source itself — that would open the supply pool under the
//     impact flag, past the code-flow joint check. A
//     supply-probe failure therefore darkens supply routes only,
//     never the pilot. Values are never logged.
func applyImpactCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, b *boot, chains *supplyChainChainSource, log *slog.Logger) error {
	on := api.ImpactComputeEnabled(getenv)
	srv.WithImpactCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.ImpactComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("impact compute is on but the lane is unconfigured",
			"flag", api.ImpactComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: impact compute (%s): %w", api.ImpactComputeEnvVar, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		source, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: impact compute (%s): %w", api.ImpactComputeEnvVar, err)
		}
		if source != nil {
			query = source.QueryRunner()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("impact compute is on but the graph reads are unconfigured; flipped routes answer the local 503",
			"flag", api.ImpactComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
	}
	db, instruments := impactBorrowedReader(b)
	mux, err := buildImpactMuxForFlag(scoped, getenv, apiKey, db, query, instruments, log, api.ImpactComputeEnvVar)
	if err != nil {
		return err
	}
	srv.WithImpactLibrary(mux).WithImpactGraphReady(graphReady)
	log.Info("impact compute lane wired",
		"flag", api.ImpactComputeEnvVar,
		"graph_ready", graphReady,
		"db_borrowed", db != nil,
		"request_budget_ms", api.ImpactRequestBudget.Milliseconds())
	return nil
}

// impactBorrowedReader returns the probed supply reader's DB and
// instruments when the supply lane already built one in this
// boot, else nil for both (ruling Q2.1). It reads the memoized
// reader field only — set exclusively on a compatible probe —
// and never calls the supply source, so the impact flag can
// never open the supply pool.
func impactBorrowedReader(b *boot) (*sql.DB, *coreserve.Instruments) {
	if b == nil || b.supplyChainReader == nil || b.supplyChainReader.reader == nil {
		return nil, nil
	}
	return b.supplyChainReader.reader.DB, b.supplyChainReader.reader.Instruments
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

// buildImpactMuxForFlag builds the impact-specific coreserve mux:
// Graph is the shared graphread QueryRunner (nil on the
// missing-graph build, whose flipped routes the seam keeps on
// the local 503), DB the borrowed-or-nil supply reader handle,
// Profile and GraphBackend the pin deployment values,
// GovernanceAudit explicitly nil. flag names the lane in a
// build refusal.
func buildImpactMuxForFlag(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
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
