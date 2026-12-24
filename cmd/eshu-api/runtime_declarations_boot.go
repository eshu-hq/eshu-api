// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Runtime-declarations boot (epic #69, issue #440,
// POST /api/v0/runtime-declarations/query; census
// docs/decisions/runtime-declarations-census.md).
//
// Graph-only (0 PostgreSQL connections): when ESHU_API_GRAPH_READ_URI
// is absent, the lane fails closed locally with 503 without opening the
// graph. When configured, this wirer:
//
//   - Reuses the boot's shared scoped-token chain (deps.SupplyChains)
//     so credentials are judged identically across sibling muxes; a
//     broken registry refuses the boot, and an absent enforcement
//     source leaves the lane unwired (requests reject with 401 at the
//     W8b-narrow gate with zero core calls, never dev mode) without
//     opening the graph.
//   - Reuses the boot's shared memoized graphReadRuntime (deps.Graph),
//     deriving source.QueryRunner().ForRuntimeDeclarationsLane()
//     (span name graphread.runtime_declaration_query and
//     on the same Bolt driver pool, slots
//     semaphore, AccessModeRead, write-token scanner, and 10 s
//     statement timeout. Absent graph opt-in returns missing
//     ESHU_API_GRAPH_READ_URI so the lane fails closed locally with
//     503 and makes zero core calls; invalid graph config refuses boot.
//   - Builds localquery.NewCoreServeMux with DB: nil and
//     GraphDriven: false (leaving GraphDriven false avoids starting
//     InfraHandler's background fulltext readiness watcher;
//     runtimedeclaration.Handler reads only Graph, Profile, and
//     Instruments).

const (
	runtimeDeclarationsQueryProfile = localquery.QueryProfile("production")
	runtimeDeclarationsGraphBackend = localquery.GraphBackendNeo4j
)

func init() {
	registerWaveLaneWirer(api.WaveLaneRuntimeDeclarations, wireRuntimeDeclarationsCompute)
}

// runtimeDeclarationsGateGetenv is the filtered getenv passed to the
// runtime-declarations coreserve mux. The pinned handler reads zero
// environment variables directly, so every key returns empty.
func runtimeDeclarationsGateGetenv() func(string) string {
	return func(string) string { return "" }
}

func wireRuntimeDeclarationsCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	lane := string(api.WaveLaneRuntimeDeclarations)
	if !envPresent(deps.Getenv, graphread.EnvURI) {
		return nil, []string{graphread.EnvURI}, nil
	}
	if err := validateProductionQueryProfile(deps.Getenv, "runtime declarations compute"); err != nil {
		return nil, nil, err
	}
	scoped, err := supplyChainChain(deps.SupplyChains, deps.Getenv, deps.APIKey, deps.Log, lane)
	if err != nil {
		return nil, nil, err
	}
	if scoped == nil {
		return nil, []string{"enforcement source (shared key or " + scopedTokensFileEnv + ")"}, nil
	}
	if deps.Graph == nil {
		return nil, []string{graphread.EnvURI}, nil
	}
	_, enabled, err := deps.Graph.load()
	if err != nil {
		return nil, nil, err
	}
	if !enabled {
		return nil, []string{graphread.EnvURI}, nil
	}
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	source, err := deps.Graph.open()
	if err != nil {
		return nil, nil, err
	}
	var runner *graphread.QueryRunner
	if source != nil {
		runner = source.QueryRunner().ForRuntimeDeclarationsLane()
	}
	if runner == nil {
		return nil, []string{graphread.EnvURI}, nil
	}
	if owned && deps.Server != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	mux, err := newCoreServeMuxWithUnified(deps.unifiedAuth(), localquery.CoreServeDeps{
		DB:                        nil,
		Graph:                     runner,
		Getenv:                    runtimeDeclarationsGateGetenv(),
		APIKey:                    deps.APIKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(deps.Getenv, deps.APIKey != ""),
		GovernanceAudit:           nil,
		Instruments:               tel.instruments,
		Logger:                    deps.Log,
		Profile:                   runtimeDeclarationsQueryProfile,
		GraphBackend:              runtimeDeclarationsGraphBackend,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("runtime-declarations library mux: %w", err)
	}
	return mux, nil, nil
}
