// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// codeSearchRanker is the structural ranker interface the lane
// handler accepts. Its method set is identical to core's internal
// codemodel.CodeResultReranker, which the satellite cannot import,
// so the coreserve.NewCodeHybridRankerFromEnv(getenv) result (nil
// when semantic search is unset) satisfies it directly. A nil
// ranker serves the lexical content order unchanged, exactly as
// core does when the ranker is unset.
type codeSearchRanker interface {
	Rerank(ctx context.Context, repoID, query string, results []map[string]any) ([]map[string]any, bool)
}

// applyCodeSearchCompute reads the search compute flag once at
// boot (satellite eshu-hq/eshu-api#393) and wires the lane over the
// shared code-stores runtime (cmd/eshu-api/code_stores_boot.go):
// OFF keeps the core forward and never calls source; ON serves
// locally through core's search mount built over the stores'
// guarded Postgres content reader, threading the optional hybrid
// ranker evaluated from the environment at boot (nil without
// semantic-search config keeps the lexical content order), or
// answers the dest local 503 over a nil lane handler when a
// piece is missing; invalid stores configuration refuses the
// boot.
func applyCodeSearchCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeSearchComputeEnabled(getenv)
	srv.WithCodeSearchCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ranker := coreserve.NewCodeHybridRankerFromEnv(getenv)
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code search compute (%s): %w", api.CodeSearchComputeEnvVar, err)
	}
	if handler := codeSearchLaneHandler(stores, ranker); handler != nil {
		srv.WithCodeSearchHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	}
	if len(missing) > 0 {
		log.Error("code search compute is on but the lane is unconfigured",
			"flag", api.CodeSearchComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code search compute lane wired",
		"flag", api.CodeSearchComputeEnvVar,
		"request_budget_ms", api.CodeSearchRequestBudget.Milliseconds())
	return nil
}

// codeSearchLaneHandler builds the flag-ON search handler over
// the shared stores: the pinned coreserve search mount over the
// guarded content reader the stores runtime opened, threading the
// boot-evaluated hybrid ranker (nil serves the lexical content
// order unchanged). It opens no drivers, pools, or transports. A
// nil content pool never reaches the mount — core's content
// reader constructor answers a literal nil for a nil pool and the
// search handler would dereference it — so the builder returns
// nil and the lane serves the dest local 503. A mount failure on
// the builder-owned mux cannot happen (the mount only fails on a
// nil mux, which is never passed); it maps to nil like the nil
// pool, so the lane serves the dest local 503.
func codeSearchLaneHandler(stores *codeStores, ranker codeSearchRanker) http.Handler {
	if stores == nil || stores.contentDB == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeSearch(mux, coreserve.CodeSearchDeps{
		Content:      coreserve.NewCodeContentReader(stores.contentDB, nil),
		HybridRanker: ranker,
	}); err != nil {
		return nil
	}
	return mux
}
