// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// Capabilities boot (epic #69, issue #197, census
// docs/decisions/capabilities-census.md). GET /api/v0/capabilities is
// a pure in-memory static read over the embedded generated capability
// catalog: zero PostgreSQL connections, zero Neo4j connections, zero
// poolbudget terms. The mux builds over coreserve.NewCoreServeMux with
// DB: nil, Graph: nil, Getenv: nil, GovernanceAudit: nil, and Profile
// pinned to production; it shares the boot's scoped-token chain
// through supplyChainChainSource.

// capabilitiesQueryProfile pins the deployment query profile so
// truth.profile matches core's production profile explicitly.
const capabilitiesQueryProfile = coreserve.QueryProfile("production")

// applyCapabilitiesCompute reads the capabilities compute flag once at
// boot and wires the lane:
//
//   - OFF (default): only the flag is read; no library mux is built,
//     no stores are touched, and the route keeps its core forward.
//   - ON: the shared scoped-token chain resolves first (a broken
//     registry refuses the boot under this flag). With no enforcement
//     source (empty shared key and no scoped-token file) the lane
//     stays unmounted, one error-level line names the missing source,
//     and callers get the gate's standing 401 on an empty key (or the
//     defense-in-depth local 503 if reached directly). With an
//     enforcement source, the store-free production-profile mux builds
//     with an empty Getenv allowlist (so unrelated environment variables
//     never fail mux construction) and attaches to srv. Values are never
//     logged.
func applyCapabilitiesCompute(srv *api.Server, getenv func(string) string, apiKey string, chains *supplyChainChainSource, log *slog.Logger) error {
	on := api.CapabilitiesComputeEnabled(getenv)
	srv.WithCapabilitiesCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "capabilities compute ("+api.CapabilitiesComputeEnvVar+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.CapabilitiesComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("capabilities compute is on but the lane is unconfigured",
			"flag", api.CapabilitiesComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	mux, err := buildCapabilitiesMuxUnified(chains.unifiedAuth(), scoped, getenv, apiKey, log)
	if err != nil {
		return err
	}
	srv.WithCapabilitiesLibrary(mux)
	log.Info("capabilities compute lane wired",
		"flag", api.CapabilitiesComputeEnvVar,
		"request_budget_ms", api.CapabilitiesRequestBudget.Milliseconds())
	return nil
}

// buildCapabilitiesMuxUnified builds the store-free capabilities coreserve
// mux: DB, Graph, and GovernanceAudit stay nil, Getenv is an explicit
// empty allowlist, Profile is pinned to production, and credentials
// judge through the shared scoped-token / unified-auth chain.
func buildCapabilitiesMuxUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Logger:                    log,
		Profile:                   capabilitiesQueryProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: capabilities library mux: %w", api.CapabilitiesComputeEnvVar, err)
	}
	return mux, nil
}
