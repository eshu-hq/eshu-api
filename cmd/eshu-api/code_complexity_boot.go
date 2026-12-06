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

// applyCodeComplexityCompute reads the complexity compute flag
// once at boot (satellite eshu-hq/eshu-api#375) and wires the lane
// over the shared code-stores runtime
// (cmd/eshu-api/code_stores_boot.go): OFF keeps the core forward
// and never calls source; ON serves locally through core's
// complexity mount built over the stores' guarded graph reader
// plus the guarded content reader. A missing piece with no
// handler answers the dest local 503 over the unconfigured lane;
// a nil content pool still mounts degraded (selector-only) and
// wires the handler, so the lane serves canonical reads locally.
// Invalid stores configuration refuses the boot.
func applyCodeComplexityCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeScanComplexityComputeEnabled(getenv)
	srv.WithCodeComplexityCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code complexity compute (%s): %w", api.CodeScanComplexityComputeEnvVar, err)
	}
	handler := codeComplexityLaneHandler(stores)
	if handler != nil {
		srv.WithCodeComplexityHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	}
	if len(missing) > 0 {
		if handler == nil {
			log.Error("code complexity compute is on but the lane is unconfigured",
				"flag", api.CodeScanComplexityComputeEnvVar,
				"missing", strings.Join(missing, ", "))
			return nil
		}
		log.Error("code complexity compute is on but the lane is degraded",
			"flag", api.CodeScanComplexityComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code complexity compute lane wired",
		"flag", api.CodeScanComplexityComputeEnvVar,
		"request_budget_ms", api.CodeComplexityRequestBudget.Milliseconds())
	return nil
}

// codeComplexityLaneHandler builds the flag-ON complexity handler
// over the shared stores: the pinned coreserve complexity mount
// over the guarded graph reader plus the guarded content reader
// the stores runtime opened. It opens no drivers, pools, or
// transports. A nil graph reader never reaches the mount —
// upstream MountCodeComplexity dispatches on it with no nil guard
// — so the builder returns nil and the lane serves the dest local
// 503. A nil Content still mounts degraded (selector-only): the
// canonical "repo-1" list path short-circuits the selector and
// performs no enrichment, so it answers the full 200 page; a
// name/slug selector answers core's 400 where prod (with Content)
// resolves it. The mount itself cannot fail: it reports an error
// only for a nil mux (pinned coreserve v0.8.0, core
// internal/query/codequery/code_graph_scan_mount.go), and the mux
// below is freshly made (TestMountCodeComplexityNilMuxContract pins
// that contract hermetically), so the build returns the handler
// directly.
func codeComplexityLaneHandler(stores *codeStores) http.Handler {
	deps := coreserve.CodeGraphScanDeps{}
	if stores != nil {
		// Reader is nil-safe on a nil graph handle; the nil
		// check below keeps that nil from reaching the mount,
		// which has no nil guard of its own.
		deps.Neo4j = stores.graph.Reader()
		if stores.contentDB != nil {
			deps.Content = coreserve.NewCodeContentReader(stores.contentDB, nil)
		}
	}
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	_ = coreserve.MountCodeComplexity(mux, deps)
	return mux
}
