// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Dependencies boot (epic #69, eshu-hq/eshu-api#212; census
// docs/decisions/dependencies-census.md). Neo4j/NornicDB-only read lane:
// zero PostgreSQL pools, zero poolbudget delta. Reuses the boot's shared
// graphReadRuntime (one Neo4j driver, one slots semaphore) and the shared
// supplyChainChainSource scoped-token chain. GovernanceAudit stays nil,
// so the local lane appends no read-authz audit rows.

// Pin deployment values for the dependencies mux, matching every sibling
// graph-backed lane (production profile, neo4j graph backend).
const (
	dependenciesQueryProfile = coreserve.QueryProfile("production")
	dependenciesGraphBackend = coreserve.GraphBackend("neo4j")
)

// applyDependenciesCompute reads ESHU_API_DEPENDENCIES_COMPUTE once at
// boot and wires the dependencies local-compute lane.
//
//   - OFF (default): only the flag is read; no mux is built, the graph
//     runtime is never asked, and GET /api/v0/dependencies keeps its
//     W8b-narrow core forward byte for byte.
//   - ON: builds the shared scoped-token chain first (a broken registry
//     refuses the boot under this flag). With no enforcement source the
//     lane stays unmounted, logs one error-level line, and opens no graph.
//   - ON with an enforcement source asks the shared graphReadRuntime:
//     invalid graph config refuses the boot under this flag; absent graph
//     config logs the missing piece, skips mux allocation, and wires the
//     lane degraded (graphReady=false, so flag-ON calls answer the dest
//     local 503 and never relay). With the graph open, the mux builds over
//     source.QueryRunner() (DB: nil, explicit
//     empty Getenv allowlist, GovernanceAudit: nil). Values are never
//     logged.
func applyDependenciesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, chains *supplyChainChainSource, log *slog.Logger) error {
	on := api.DependenciesComputeEnabled(getenv)
	srv.WithDependenciesCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "dependencies compute ("+api.DependenciesComputeEnvVar+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.DependenciesComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("dependencies compute is on but the lane is unconfigured",
			"flag", api.DependenciesComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return fmt.Errorf("eshu-api: dependencies compute (%s): %w", api.DependenciesComputeEnvVar, err)
	}
	var runner coreserve.GraphQuery
	if enabled {
		source, err := graph.open()
		if err != nil {
			return fmt.Errorf("eshu-api: dependencies compute (%s): %w", api.DependenciesComputeEnvVar, err)
		}
		if source != nil {
			runner = source.QueryRunner()
		}
	}
	graphReady := runner != nil
	if !graphReady {
		log.Error("dependencies compute is on but the graph reads are unconfigured; route answers the local 503",
			"flag", api.DependenciesComputeEnvVar,
			"missing", "graph read ("+graphread.EnvURI+")")
	} else {
		mux, err := buildDependenciesMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, runner, log, api.DependenciesComputeEnvVar)
		if err != nil {
			return err
		}
		srv.WithDependenciesLibrary(mux)
	}
	srv.WithDependenciesGraphReady(graphReady)
	log.Info("dependencies compute lane wired",
		"flag", api.DependenciesComputeEnvVar,
		"graph_ready", graphReady,
		"library", graphReady,
		"request_budget_ms", api.DependenciesRequestBudget.Milliseconds())
	return nil
}

// buildDependenciesMuxForFlagUnified builds the graph-only coreserve mux for
// GET /api/v0/dependencies: DB is explicitly nil, Graph is the shared
// graphread QueryRunner with core's caller-deadline policy, Getenv is an
// explicit empty allowlist (pinned dependency handlers read no env keys),
// and GovernanceAudit defaults to nil unless unified auth populates it.
func buildDependenciesMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, runner coreserve.GraphQuery, log *slog.Logger, flag string) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     runner,
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Logger:                    log,
		Profile:                   dependenciesQueryProfile,
		GraphBackend:              dependenciesGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: dependencies library mux: %w", flag, err)
	}
	return mux, nil
}
