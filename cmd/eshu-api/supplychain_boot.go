// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// supplyChainBuildTimeout bounds the scoped-token chain build, the
// same bound the auth library chain uses (auth_mux_build.go): it
// reads a registry file at most.
const supplyChainBuildTimeout = 30 * time.Second

// applySupplyChainCompute reads the supply-chain compute flag once
// at boot (eshu-hq/eshu-api#311, L-SCAN pilot) and wires the lane.
//
//   - OFF (default): only the flag is read; no library mux is built
//     and the family keeps its core forwards.
//   - ON: the coreserve library mux builds once. A broken
//     scoped-token registry or a mux build failure refuses the
//     boot. With no enforcement source (an empty shared key and no
//     scoped-token file) the lane stays unmounted — an
//     unenforced library mux would answer anonymously (dev mode)
//     while the flag-off gate fails closed — and one error-level
//     line names the missing source; with an empty key callers get
//     the gate's standing 401 before any terminal runs, so the
//     unconfigured local 503 is a defense-in-depth terminal state
//     pinned by unit test, never a forward and never a production
//     path. Values are never logged.
//
// This leaf wires only the scanner-contract route (#311): its
// handler is static (no store port), so the mux needs no database.
// The later supply-chain leaves extend buildSupplyChainLibrary with
// their reader pools; no pool is opened ahead of its leaf.
func applySupplyChainCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	on := api.SupplyChainComputeEnabled(getenv)
	srv.WithSupplyChainCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	mux, err := buildSupplyChainLibrary(getenv, apiKey, log)
	if err != nil {
		return err
	}
	if mux == nil {
		log.Error("supply-chain compute is on but the lane is unconfigured",
			"flag", api.SupplyChainComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	srv.WithSupplyChainLibrary(mux)
	log.Info("supply-chain compute lane wired",
		"flag", api.SupplyChainComputeEnvVar,
		"request_budget_ms", api.SupplyChainRequestBudget.Milliseconds())
	return nil
}

// buildSupplyChainLibrary builds the supply-chain coreserve mux:
// the shared auth-chain judgment (scoped-token chain over the
// shared key and any file registry, governance posture from env)
// over a NewCoreServeMux with no store handles, mirroring
// buildAuthLibraryMux — DB, Graph, and Getenv stay nil, so every
// unmounted handler in the mux fails closed and only the wired
// supply-chain routes are ever handed a request by the seam. It
// returns a nil mux and no error when the chain has no enforcement
// source, so the caller leaves the lane unmounted.
func buildSupplyChainLibrary(getenv func(string) string, apiKey string, log *slog.Logger) (http.Handler, error) {
	ctx, cancel := context.WithTimeout(context.Background(), supplyChainBuildTimeout)
	defer cancel()
	scoped, err := coreserve.BuildScopedTokenAuth(ctx, coreserve.ScopedTokenDeps{
		Getenv: getenv,
		APIKey: apiKey,
		Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: supply-chain scoped-token chain: %w", api.SupplyChainComputeEnvVar, err)
	}
	if !scoped.EnforcementConfigured {
		return nil, nil
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Getenv:                    nil,
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		Logger:                    log,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: supply-chain library mux: %w", api.SupplyChainComputeEnvVar, err)
	}
	return mux, nil
}
