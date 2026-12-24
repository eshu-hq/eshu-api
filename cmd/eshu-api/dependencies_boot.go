// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"

	localauth "github.com/eshu-hq/eshu-api/internal/auth"
	localquery "github.com/eshu-hq/eshu-api/internal/query"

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
	dependenciesQueryProfile = localquery.QueryProfile("production")
	dependenciesGraphBackend = localquery.GraphBackend("neo4j")
)

// applyDependenciesCompute wires the dependencies local-compute lane
// when graph reads are configured (ESHU_API_GRAPH_READ_URI present).
//
//   - Absent graph URI: returns cleanly without touching graph config;
//     the route answers the local 503.
//   - Present graph URI: validates production query profile and builds
//     the shared scoped-token chain first (a broken registry refuses
//     boot). With no enforcement source the lane stays unmounted, logs
//     one error-level line, and opens no graph. Invalid graph config
//     refuses boot. With the graph open, the mux builds over
//     source.QueryRunner() (DB: nil, explicit empty Getenv allowlist,
//     GovernanceAudit: nil). Values are never logged.
func applyDependenciesCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, chains *supplyChainChainSource, log *slog.Logger) error {
	if !envPresent(getenv, graphread.EnvURI) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "dependencies compute"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "dependencies")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("dependencies compute lane is unconfigured",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	if _, _, err := graph.load(); err != nil {
		return fmt.Errorf("eshu-api: dependencies compute: %w", err)
	}
	source, err := graph.open()
	if err != nil {
		return fmt.Errorf("eshu-api: dependencies compute: %w", err)
	}
	mux, err := buildDependenciesMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, source.QueryRunner(), log, "dependencies")
	if err != nil {
		return err
	}
	srv.WithDependenciesLibrary(mux).WithDependenciesGraphReady(true)
	log.Info("dependencies compute lane wired",
		"graph_ready", true,
		"library", true,
		"request_budget_ms", api.DependenciesRequestBudget.Milliseconds())
	return nil
}

// buildDependenciesMuxForFlagUnified builds the graph-only coreserve mux for
// GET /api/v0/dependencies: DB is explicitly nil, Graph is the shared
// graphread QueryRunner with core's caller-deadline policy, Getenv is an
// explicit empty allowlist (pinned dependency handlers read no env keys),
// and GovernanceAudit defaults to nil unless unified auth populates it.
func buildDependenciesMuxForFlagUnified(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, runner localquery.GraphQuery, log *slog.Logger, lane string) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        nil,
		Graph:                     runner,
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Logger:                    log,
		Profile:                   dependenciesQueryProfile,
		GraphBackend:              dependenciesGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: dependencies library mux: %w", lane, err)
	}
	return mux, nil
}
