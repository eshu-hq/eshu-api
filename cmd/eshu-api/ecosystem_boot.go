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
	ecosystemQueryProfile = coreserve.QueryProfile("production")
	ecosystemGraphBackend = coreserve.GraphBackendNeo4j
)

// applyEcosystemCompute reads ESHU_API_ECOSYSTEM_COMPUTE once at boot
// and wires the lane:
//
//   - OFF (default): only the flag is read; no mux is built, the graph
//     runtime is never asked, and all three ecosystem routes keep their
//     D4 core forward byte for byte.
//   - ON: validates ESHU_QUERY_PROFILE (must be blank or "production").
//     With an empty shared key the lane stays unconfigured (local 503),
//     logs one error line naming the missing source, and opens no graph.
//   - ON with a shared key asks the shared graph runtime: invalid graph
//     config refuses the boot; absent graph config logs the missing
//     piece and boots degraded with graphReady=false and no library mux,
//     so all three routes answer the dest local 503 and can never reach
//     the pinned getEcosystemOverview nil-graph panic.
//   - ON with the graph open builds the coreserve mux with DB set to the
//     optional already-probed repositoriesReader handle (nil when
//     disabled/absent — zero new PG pools or poolbudget terms),
//     Graph: opened.QueryRunner().ForEcosystemLane(),
//     GraphBackend: coreserve.GraphBackendNeo4j, GraphDriven: false,
//     filtered empty Getenv, ScopedTokenResolver: nil (overwritten by
//     unified auth when configured), GovernanceAudit: nil, and wires
//     graphReady=true.
func applyEcosystemCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, log *slog.Logger) error {
	return applyEcosystemComputeUnifiedWithSummaryReader(srv, getenv, apiKey, graph, nil, nil, nil, log)
}

// applyEcosystemComputeUnifiedWithSummaryReader wires ESHU_API_ECOSYSTEM_COMPUTE
// over the shared graph runner and an optional already-probed summary reader
// DB (from repositoriesReader when active, nil otherwise — opening zero new
// PostgreSQL pools or poolbudget terms). When db is non-nil, coreserve's
// BuildCoreRouter wires InfraHandler.EcosystemSummaries and Logger so
// GET /api/v0/ecosystem/dependency-graph?include_summaries=true returns batch
// repository summaries end-to-end; when db is nil, summaries are cleanly
// omitted while the graph routes stay fully functional.
func applyEcosystemComputeUnifiedWithSummaryReader(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, db *sql.DB, instruments *coreserve.Instruments, unified *unifiedAuthBoot, log *slog.Logger) error {
	on := api.EcosystemComputeEnabled(getenv)
	srv.WithEcosystemCompute(on)
	if !on {
		return nil
	}
	if getenv != nil {
		if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
			return fmt.Errorf("eshu-api: ecosystem compute (%s): %s=%q is unsupported; leave blank or set %q",
				api.EcosystemComputeEnvVar, g2PureQueryProfileEnv, strings.TrimSpace(profile), ecosystemQueryProfile)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !laneEnforcementConfigured(unified, apiKey) {
		log.Error("ecosystem compute is on but the lane is unconfigured",
			"flag", api.EcosystemComputeEnvVar,
			"missing", "enforcement source (shared key)")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: ecosystem compute (%s): %w", api.EcosystemComputeEnvVar, err)
	}
	var query coreserve.GraphQuery
	graphReady := false
	if enabled {
		opened, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: ecosystem compute (%s): %w", api.EcosystemComputeEnvVar, err)
		}
		if opened != nil {
			query = opened.QueryRunner().ForEcosystemLane()
			graphReady = true
		}
	}
	if !graphReady {
		log.Error("ecosystem compute is on but graph reads are unconfigured; routes answer local 503",
			"flag", api.EcosystemComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
		srv.WithEcosystemGraphReady(false)
		log.Info("ecosystem compute lane wired",
			"flag", api.EcosystemComputeEnvVar,
			"graph_ready", false,
			"library", false,
			"summaries_ready", db != nil,
			"request_budget_ms", api.EcosystemRequestBudget.Milliseconds())
		return nil
	}
	mux, err := buildEcosystemMuxForFlagUnifiedWithDB(unified, getenv, apiKey, db, query, instruments, log, api.EcosystemComputeEnvVar)
	if err != nil {
		return err
	}
	srv.WithEcosystemLibrary(mux).WithEcosystemGraphReady(true)
	log.Info("ecosystem compute lane wired",
		"flag", api.EcosystemComputeEnvVar,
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
func buildEcosystemMuxForFlag(getenv func(string) string, apiKey string, graph coreserve.GraphQuery, log *slog.Logger, flag string) (http.Handler, error) {
	return buildEcosystemMuxForFlagUnifiedWithDB(nil, getenv, apiKey, nil, graph, nil, log, flag)
}

func buildEcosystemMuxForFlagUnifiedWithDB(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	if graph == nil {
		return nil, fmt.Errorf("eshu-api: %s on: ecosystem library mux requires a graph runner", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		GraphBackend:              ecosystemGraphBackend,
		GraphDriven:               false,
		Getenv:                    ecosystemGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   ecosystemQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: ecosystem library mux: %w", flag, err)
	}
	return mux, nil
}
