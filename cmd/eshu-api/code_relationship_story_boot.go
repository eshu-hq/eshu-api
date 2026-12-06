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

// applyCodeRelationshipStoryCompute reads the relationship-story
// compute flag once at boot (satellite eshu-hq/eshu-api#391) and
// wires the lane over the shared code-stores runtime
// (cmd/eshu-api/code_stores_boot.go): OFF keeps the core forward
// and never calls source; ON serves locally through core's
// relationship-story mount built over the stores' graph backend
// from the CodeGraph handle's Backend() plus the guarded graph
// reader and the guarded content reader the stores runtime
// opened, with ContentRelationships always the non-nil production
// builder; a degraded mount answers core's own store-unavailable
// 503 when a piece is missing; invalid stores configuration
// refuses the boot.
func applyCodeRelationshipStoryCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeRelationshipStoryComputeEnabled(getenv)
	srv.WithCodeRelationshipStoryCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code relationship-story compute (%s): %w", api.CodeRelationshipStoryComputeEnvVar, err)
	}
	if handler := codeRelationshipStoryLaneHandler(stores); handler != nil {
		srv.WithCodeRelationshipStoryHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	}
	if len(missing) > 0 {
		log.Error("code relationship-story compute is on but the lane is unconfigured",
			"flag", api.CodeRelationshipStoryComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code relationship-story compute lane wired",
		"flag", api.CodeRelationshipStoryComputeEnvVar,
		"request_budget_ms", api.CodeRelationshipStoryRequestBudget.Milliseconds())
	return nil
}

// codeRelationshipStoryLaneHandler builds the flag-ON
// relationship-story handler over the shared stores: the pinned
// coreserve story mount over the graph backend from the CodeGraph
// handle's Backend() plus the guarded graph reader and the guarded
// content reader the stores runtime opened. It opens no drivers,
// pools, or transports. The lane guards Backend()/Reader() behind
// `stores.graph != nil` (a failed verify degrades the stores to a
// nil graph handle), so a nil graph never refuses the mount: the
// lane mounts over the zero backend and serves core's own
// store-unavailable 503 at request time (the lane's pinned
// no-graph posture, byte-matched against the direct mount).
// ContentRelationships is always the non-nil production builder
// (assigned inside the lane builder), so the no-graph fallback
// never keeps core's fail-closed 503. A mount failure on the
// builder-owned mux cannot happen (the mount only fails on a nil
// mux, which is never passed); it maps to nil like the impossible
// error, so the lane serves the dest local 503.
func codeRelationshipStoryLaneHandler(stores *codeStores) http.Handler {
	deps := coreserve.CodeRelationshipsDeps{}
	var backend coreserve.GraphBackend
	if stores != nil {
		// A failed verify degrades the stores to a nil graph
		// handle (cmd/eshu-api/code_stores_boot.go): guard
		// before Backend()/Reader() exactly as the sibling lanes
		// do, instead of relying on nil-receiver safety.
		if stores.graph != nil {
			backend = stores.graph.Backend()
			deps.Neo4j = stores.graph.Reader()
		}
		if stores.contentDB != nil {
			deps.Content = coreserve.NewCodeContentReader(stores.contentDB, nil)
		}
	}
	handler, err := api.BuildCodeRelationshipStoryHandler(backend, deps)
	if err != nil {
		return nil
	}
	return handler
}
