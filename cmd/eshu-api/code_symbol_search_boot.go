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

// codeSymbolSearchRanker is the structural ranker interface the
// lane handler accepts. Its method set is identical to core's
// internal codemodel.CodeResultReranker, which the satellite
// cannot import, so the coreserve.NewCodeHybridRankerFromEnv(getenv)
// result (nil when semantic search is unset) satisfies it
// directly. The symbol-search route never consults it: a nil
// ranker serves the lexical content order unchanged, exactly as
// core does when the ranker is unset, and a non-nil ranker
// answers byte-identically (pinned by the lane proof test).
type codeSymbolSearchRanker interface {
	Rerank(ctx context.Context, repoID, query string, results []map[string]any) ([]map[string]any, bool)
}

// applyCodeSymbolSearchCompute reads the symbol-search compute
// flag once at boot (satellite eshu-hq/eshu-api#396) and wires the
// lane over the shared code-stores runtime
// (cmd/eshu-api/code_stores_boot.go): OFF keeps the core forward
// and never calls source; ON serves locally through core's
// symbol-search mount built over the stores' guarded Postgres
// content reader, threading the optional hybrid ranker evaluated
// from the environment at boot (nil without semantic-search
// config keeps the lexical content order), or answers the dest
// local 503 over a nil lane handler when a piece is missing;
// invalid stores configuration refuses the boot.
func applyCodeSymbolSearchCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeSymbolSearchComputeEnabled(getenv)
	srv.WithCodeSymbolSearchCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ranker := coreserve.NewCodeHybridRankerFromEnv(getenv)
	handler, missing, err := codeSymbolSearchStoresHandler(source, ranker)
	if err != nil {
		return fmt.Errorf("eshu-api: code symbol-search compute (%s): %w", api.CodeSymbolSearchComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeSymbolSearchHandler(handler)
	}
	if len(missing) > 0 {
		log.Error("code symbol-search compute is on but the lane is unconfigured",
			"flag", api.CodeSymbolSearchComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code symbol-search compute lane wired",
		"flag", api.CodeSymbolSearchComputeEnvVar,
		"request_budget_ms", api.CodeSymbolSearchRequestBudget.Milliseconds())
	return nil
}

// codeSymbolSearchStoresHandler builds the flag-ON symbol-search
// handler over the shared stores: the pinned coreserve
// symbol-search mount over the guarded content reader the stores
// runtime opened, threading the boot-evaluated hybrid ranker. It
// never returns a nil handler without a missing piece: nil stores
// or a nil content pool is a missing piece — core's content reader
// constructor answers a literal nil for a nil pool and the
// symbol-search handler would dereference it — so the lane serves
// the dest local 503. A mount failure on the builder-owned mux
// cannot happen (the mount only fails on a nil mux, which is never
// passed) and maps to the same unopened-pool piece.
func codeSymbolSearchStoresHandler(source codeStoresSource, ranker codeSymbolSearchRanker) (http.Handler, []string, error) {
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
	if stores.contentDB == nil {
		return nil, []string{"code stores content pool (unopened)"}, nil
	}
	if handler := codeSymbolSearchLaneHandler(stores, ranker); handler != nil {
		return wrapCoreAuthWithUnified(stores.unifiedAuth(), handler), nil, nil
	}
	return nil, []string{"code stores content pool (unopened)"}, nil
}

// codeSymbolSearchLaneHandler builds the flag-ON symbol-search
// handler over the shared stores: the pinned coreserve
// symbol-search mount over the guarded content reader the stores
// runtime opened, threading the boot-evaluated hybrid ranker (nil
// serves the lexical content order unchanged; the symbol route
// never consults it). It opens no drivers, pools, or transports.
// A nil content pool never reaches the mount — core's content
// reader constructor answers a literal nil for a nil pool and the
// symbol-search handler would dereference it — so the builder
// returns nil and the lane serves the dest local 503. A mount
// failure on the builder-owned mux cannot happen (the mount only
// fails on a nil mux, which is never passed); it maps to nil like
// the nil pool, so the lane serves the dest local 503.
func codeSymbolSearchLaneHandler(stores *codeStores, ranker codeSymbolSearchRanker) http.Handler {
	if stores == nil || stores.contentDB == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeSymbolSearch(mux, coreserve.CodeSearchDeps{
		Content:      coreserve.NewCodeContentReader(stores.contentDB, nil),
		HybridRanker: ranker,
	}); err != nil {
		return nil
	}
	return mux
}
