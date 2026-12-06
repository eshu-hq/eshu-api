// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// applyCodeCallChainCompute reads the call-chain compute flag once
// at boot (satellite eshu-hq/eshu-api#372) and wires the lane over
// the shared code stores (cmd/eshu-api/code_stores_boot.go): OFF
// keeps the core forward and never calls source; ON serves locally
// through core's call-chain mount over the already-opened graph
// handle plus the guarded content pool, or answers the dest local
// 503 when a piece is missing; invalid stores configuration
// refuses the boot.
//
// A nil Neo4j reader never reaches a mount: the lane stays
// unconfigured (the dest local 503, never a forward), the same
// nil-reader refusal api/codeCallChainHandler pins.
func applyCodeCallChainCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeCallChainComputeEnabled(getenv)
	srv.WithCodeCallChainCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "code-graph call-chain compute ("+api.CodeCallChainComputeEnvVar+")"); err != nil {
		return err
	}
	handler, missing, err := codeCallChainStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code-graph call-chain compute (%s): %w", api.CodeCallChainComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeCallChainHandler(handler)
	}
	if len(missing) > 0 {
		log.Error("code-graph call-chain compute is on but the lane is unconfigured",
			"flag", api.CodeCallChainComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code-graph call-chain compute lane wired",
		"flag", api.CodeCallChainComputeEnvVar,
		"request_budget_ms", api.CodeCallChainRequestBudget.Milliseconds())
	return nil
}

// codeCallChainStoresHandler builds the flag-ON local handler over
// the already-opened stores: the backend selects the graph adapter
// while deps carries the opened Neo4j reader, the guarded content
// reader (nil pool mounts degraded, selector-only), and the
// production profile. It never returns a nil handler without a
// missing piece, and a nil reader is a missing piece: the reader
// is never dispatched into a mount.
func codeCallChainStoresHandler(source codeStoresSource) (http.Handler, []string, error) {
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	if stores == nil {
		return nil, []string{"code stores (source returned none)"}, nil
	}
	reader := stores.graph.Reader()
	if reader == nil {
		return nil, []string{"code stores graph (no reader in this build)"}, nil
	}
	deps := coreserve.CodeGraphDeps{
		GraphBackend: stores.graph.Backend(),
		Neo4j:        reader,
		Profile:      coreserve.QueryProfile("production"),
	}
	// A nil pool returns a literal nil content interface, so the
	// mount serves degraded (selector-only) exactly as the api
	// lane pins it.
	deps.Content = coreserve.NewCodeContentReader(stores.contentDB, nil)
	mux := http.NewServeMux()
	if err := coreserve.MountCodeCallChain(mux, deps); err != nil {
		return nil, []string{"code-graph call-chain mount (mount refused: " + err.Error() + ")"}, nil
	}
	return wrapCoreAuthWithUnified(stores.unifiedAuth(), mux), nil, nil
}
