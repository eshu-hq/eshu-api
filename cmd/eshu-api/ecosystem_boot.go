// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Ecosystem boot (epic #69, issues #219 GET /api/v0/ecosystem/overview,
// #407 POST /api/v0/ecosystem/graph-summary, and eshu#12675 GET
// /api/v0/ecosystem/dependency-graph). The overview and graph-summary
// routes are strictly Neo4j-only; GET /api/v0/ecosystem/dependency-graph
// additionally reuses the already-opened, probed repositoriesReader
// PostgreSQL handle when active for batch repository summaries
// (include_summaries=true) — opening zero new PostgreSQL pools, zero PG
// poolbudget delta, zero writes, and zero GovernanceAudit rows (and
// keeping DB: nil when repositoriesReader is disabled or unprobed). The
// lane reuses the boot's shared graphReadRuntime (one driver, one slots
// semaphore) through ForEcosystemLane (graphread.EcosystemSpanName +
// core's caller-deadline policy).
//
// GraphDriven is explicitly false so BuildCoreRouter's
// startCoreInfraSearchKeyRead / fulltext.Start never spawns its
// uncancelled 5-minute background Readiness.Watch goroutine.
// ScopedTokenResolver stays nil (shared-key carve-out behind
// d4ReadGate; foreign credentials relay explicitly to core) and
// GovernanceAudit stays nil (no read-authz audit writes on the local
// lane).

const (
	ecosystemQueryProfile = localquery.QueryProfile("production")
	ecosystemGraphBackend = localquery.GraphBackendNeo4j
)

// applyEcosystemCompute wires the ecosystem lane when
// ESHU_API_GRAPH_READ_URI is present.
func applyEcosystemCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, log *slog.Logger) error {
	return applyEcosystemComputeUnifiedWithSummaryReader(srv, getenv, apiKey, graph, nil, nil, nil, log)
}

// applyEcosystemComputeUnifiedWithSummaryReader wires the ecosystem lane
// over the shared graph runner and an optional already-probed summary reader
// DB (from repositoriesReader when active, nil otherwise — opening zero new
// PostgreSQL pools or poolbudget terms). When db is non-nil, coreserve's
// BuildCoreRouter wires InfraHandler.EcosystemSummaries and Logger so
// GET /api/v0/ecosystem/dependency-graph?include_summaries=true returns batch
// repository summaries end-to-end; when db is nil, summaries are cleanly
// omitted while the graph routes stay fully functional.
func applyEcosystemComputeUnifiedWithSummaryReader(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, db *sql.DB, instruments *localtelemetry.Instruments, unified *unifiedAuthBoot, log *slog.Logger) error {
	if !envPresent(getenv, graphread.EnvURI) {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: ecosystem compute: %s=%q is unsupported; leave blank or set %q",
				g2PureQueryProfileEnv, strings.TrimSpace(profile), ecosystemQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("ecosystem compute lane is unconfigured",
			"missing", "enforcement source (shared key)")
		return nil
	}
	if _, _, err := graph.load(); err != nil {
		return fmt.Errorf("eshu-api: ecosystem compute: %w", err)
	}
	opened, err := graph.open()
	if err != nil {
		return fmt.Errorf("eshu-api: ecosystem compute: %w", err)
	}
	mux, err := buildEcosystemMuxForFlagUnifiedWithDB(unified, getenv, apiKey, db, opened.QueryRunner().ForEcosystemLane(), instruments, log, "ecosystem")
	if err != nil {
		return err
	}
	srv.WithEcosystemLibrary(mux).WithEcosystemGraphReady(true)
	log.Info("ecosystem compute lane wired",
		"graph_ready", true,
		"library", true,
		"summaries_ready", db != nil,
		"request_budget_ms", api.EcosystemRequestBudget.Milliseconds())
	return nil
}

// ecosystemGateGetenv returns an empty allowlist: the pinned ecosystem
// handlers read zero environment variables directly (Governance derives
// from the unfiltered getenv at the build site, and keeping
// ESHU_INFRA_SEARCH_KEY_READ empty reinforces GraphDriven: false).
func ecosystemGateGetenv() func(string) string {
	return func(string) string { return "" }
}

// buildEcosystemMuxForFlag builds the Neo4j-only coreserve mux for
// GET /api/v0/ecosystem/overview, GET /api/v0/ecosystem/dependency-graph,
// and POST /api/v0/ecosystem/graph-summary: DB is nil (zero PG), Graph is
// the non-nil shared graphread QueryRunner derived via ForEcosystemLane,
// GraphDriven is false (no fulltext watch goroutine), Getenv is an empty
// allowlist, and GovernanceAudit is nil.
func buildEcosystemMuxForFlag(getenv func(string) string, apiKey string, graph localquery.GraphQuery, log *slog.Logger, lane string) (http.Handler, error) {
	return buildEcosystemMuxForFlagUnifiedWithDB(nil, getenv, apiKey, nil, graph, nil, log, lane)
}

func buildEcosystemMuxForFlagUnifiedWithDB(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if graph == nil {
		return nil, fmt.Errorf("eshu-api: %s: ecosystem library mux requires a graph runner", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		GraphBackend:              ecosystemGraphBackend,
		GraphDriven:               false,
		Getenv:                    ecosystemGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   ecosystemQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: ecosystem library mux: %w", lane, err)
	}
	return mux, nil
}
