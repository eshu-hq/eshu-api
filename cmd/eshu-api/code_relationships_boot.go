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

// applyCodeRelationshipsCompute reads the relationships compute
// flag once at boot (satellite eshu-hq/eshu-api#390) and wires the
// lane over the shared code-stores runtime
// (cmd/eshu-api/code_stores_boot.go): OFF keeps the core forward
// and never calls source; ON serves locally through core's
// relationships mount built over the stores' guarded graph reader
// plus the guarded Postgres content reader with the always-non-nil
// production ContentRelationships builder, or answers core's own
// unknown-entity 404 over the degraded mount when a piece is
// missing; invalid stores configuration refuses the boot.
func applyCodeRelationshipsCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeRelationshipsComputeEnabled(getenv)
	srv.WithCodeRelationshipsCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code relationships compute (%s): %w", api.CodeRelationshipsComputeEnvVar, err)
	}
	if handler := codeRelationshipsLaneHandler(stores); handler != nil {
		srv.WithCodeRelationshipsHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	}
	if len(missing) > 0 {
		log.Error("code relationships compute is on but the lane is unconfigured",
			"flag", api.CodeRelationshipsComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code relationships compute lane wired",
		"flag", api.CodeRelationshipsComputeEnvVar,
		"request_budget_ms", api.CodeRelationshipsRequestBudget.Milliseconds())
	return nil
}

// codeRelationshipsLaneHandler builds the flag-ON relationships
// handler over the shared stores: the pinned coreserve
// relationships mount over the graph backend from the CodeGraph
// handle's Backend() plus the guarded graph reader and the
// guarded content reader the stores runtime opened. It opens no
// drivers, pools, or transports. Reader and Backend are nil-safe
// on a nil graph handle, and the mount dispatches on them without
// a nil guard of its own, so a nil graph never refuses the mount:
// the lane mounts and serves core's own unknown-entity 404 at
// request time. ContentRelationships is always the non-nil
// production builder (assigned inside the lane builder), so the
// content-fallback path never keeps core's fail-closed 503. A
// mount failure on the builder-owned mux cannot happen (the mount
// only fails on a nil mux, which is never passed); it maps to nil
// like the impossible error, so the lane serves the dest local
// 503.
func codeRelationshipsLaneHandler(stores *codeStores) http.Handler {
	deps := coreserve.CodeRelationshipsDeps{}
	var backend coreserve.GraphBackend
	if stores != nil {
		backend = stores.graph.Backend()
		deps.Neo4j = stores.graph.Reader()
		if stores.contentDB != nil {
			deps.Content = coreserve.NewCodeContentReader(stores.contentDB, nil)
		}
	}
	handler, err := api.BuildCodeRelationshipsHandler(backend, deps)
	if err != nil {
		return nil
	}
	return handler
}
