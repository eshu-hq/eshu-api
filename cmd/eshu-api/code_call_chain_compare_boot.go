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

// applyCodeCallChainCompareCompute reads the call-chain compare
// compute flag once at boot (satellite eshu-hq/eshu-api#373) and
// wires the lane over the shared code-stores runtime
// (cmd/eshu-api/code_stores_boot.go), following the code-flow lane
// apply shape (cmd/eshu-api/code_flow_lane_boot.go): OFF (default)
// reads only the flag and the route keeps its core forward, never
// calling source; ON serves locally through the pinned coreserve
// compare mount over the already-opened graph stores, or answers
// the dest local 503 over a nil lane handler when a piece is
// missing; invalid stores configuration refuses the boot.
func applyCodeCallChainCompareCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeCallChainCompareComputeEnabled(getenv)
	srv.WithCodeCallChainCompareCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code-graph call-chain compare compute (%s): %w", api.CodeCallChainCompareComputeEnvVar, err)
	}
	if handler := codeCallChainCompareLaneHandler(stores); handler != nil {
		srv.WithCodeCallChainCompareHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	} else if len(missing) == 0 {
		// The lane builder refuses a nil graph with nil, and the
		// mount refuses a nil mux the same way: a nil lane handler
		// is never wired silently, exactly as the shared handler
		// guard above never returns one without a missing piece.
		missing = []string{"code-graph call-chain compare handler (mount returned none)"}
	}
	if len(missing) > 0 {
		log.Error("code-graph call-chain compare compute is on but the lane is unconfigured",
			"flag", api.CodeCallChainCompareComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code-graph call-chain compare compute lane wired",
		"flag", api.CodeCallChainCompareComputeEnvVar,
		"request_budget_ms", api.CodeCallChainCompareRequestBudget.Milliseconds())
	return nil
}

// codeCallChainCompareLaneHandler builds the flag-ON lane handler
// over the already-opened stores: the backend comes from the handle
// while deps carry the opened Neo4j and content readers plus the
// compare profile. A nil graph (a failed verify degrades the stores
// to a nil handle) never reaches a mount: the builder returns nil
// so the lane answers the dest local 503, never a forward. Profile
// is local_authoritative: the compare capability requires
// authoritative graph mode, so a production mount answers the
// capability 501. A nil content pool mounts degraded
// (selector-only); a nil mux error likewise returns nil.
func codeCallChainCompareLaneHandler(stores *codeStores) http.Handler {
	if stores == nil || stores.graph == nil {
		return nil
	}
	deps := coreserve.CodeGraphDeps{
		GraphBackend: stores.graph.Backend(),
		Neo4j:        stores.graph.Reader(),
		Content:      coreserve.NewCodeContentReader(stores.contentDB, nil),
		Profile:      coreserve.QueryProfile("local_authoritative"),
	}
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeCallChainCompare(mux, deps); err != nil {
		return nil
	}
	return mux
}
