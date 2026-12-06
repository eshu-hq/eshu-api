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

// applyCodeBundlesCompute reads the bundles compute flag once at
// boot (satellite eshu-hq/eshu-api#371) and wires the lane over the
// shared code-stores runtime (cmd/eshu-api/code_stores_boot.go):
// OFF keeps the core forward and never calls source; ON serves
// locally through core's bundles mount built over the stores'
// guarded graph reader plus the guarded Postgres content reader. A
// missing piece with no handler leaves the handler slot empty and
// the lane answers the dest local 503 naming the unconfigured
// lane; a nil content pool still mounts degraded (Content is inert
// on this route) and wires the handler. Invalid stores
// configuration refuses the boot.
func applyCodeBundlesCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeBundlesComputeEnabled(getenv)
	srv.WithCodeBundlesCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code bundles compute (%s): %w", api.CodeBundlesComputeEnvVar, err)
	}
	handler := codeBundlesLaneHandler(stores)
	if handler != nil {
		srv.WithCodeBundlesHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	}
	if len(missing) > 0 {
		if handler == nil {
			log.Error("code bundles compute is on but the lane is unconfigured",
				"flag", api.CodeBundlesComputeEnvVar,
				"missing", strings.Join(missing, ", "))
			return nil
		}
		log.Error("code bundles compute is on but the lane is degraded",
			"flag", api.CodeBundlesComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code bundles compute lane wired",
		"flag", api.CodeBundlesComputeEnvVar,
		"request_budget_ms", api.CodeBundlesRequestBudget.Milliseconds())
	return nil
}

// codeBundlesLaneHandler builds the flag-ON bundles handler over
// the shared stores: the pinned coreserve bundles mount over the
// guarded graph reader plus the guarded content reader the stores
// runtime opened. It opens no drivers, pools, or transports. A nil
// graph reader never reaches the mount — upstream
// MountCodeBundles dispatches on it with no nil guard — so the
// builder returns nil and the lane serves the dest local 503. A
// nil Content still mounts: bundles never runs the repository
// selector the sibling scan legs need, so Content is inert here.
// A mount failure on the builder-owned mux cannot happen (the
// mount only fails on a nil mux, which is never passed); it maps
// to nil like the nil graph, so the lane serves the dest local
// 503.
func codeBundlesLaneHandler(stores *codeStores) http.Handler {
	deps := coreserve.CodeGraphScanDeps{}
	if stores != nil {
		// Reader is nil-safe on a nil graph handle; the nil
		// check below keeps that nil from reaching the
		// mount, which has no nil guard of its own.
		deps.Neo4j = stores.graph.Reader()
		if stores.contentDB != nil {
			deps.Content = coreserve.NewCodeContentReader(stores.contentDB, nil)
		}
	}
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeBundles(mux, deps); err != nil {
		return nil
	}
	return mux
}
