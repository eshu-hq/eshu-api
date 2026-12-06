// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// buildCodeStructureInventoryHandler mounts the structure-inventory
// route over the shared code stores: core mount over core content
// reader on the already-opened content pool. Neo4j stays nil and
// Profile zero, so only canonical repository ids resolve (the
// census selector restriction). A nil stores, or a nil pool,
// yields core literal-nil reader: the route still mounts and
// answers core own store-unavailable 503, never a forward.
func buildCodeStructureInventoryHandler(stores *codeStores) (http.Handler, error) {
	var db *sql.DB
	if stores != nil {
		db = stores.contentDB
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeStructureInventory(mux, coreserve.CodeInvestigationDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		return nil, fmt.Errorf("mount code-structure inventory: %w", err)
	}
	return mux, nil
}

// applyCodeStructureInventoryCompute reads the structure-inventory
// compute flag once at boot (satellite eshu-hq/eshu-api#395) and
// wires the lane over the shared code stores
// (cmd/eshu-api/code_stores_boot.go), following the code-flow lane
// shape (cmd/eshu-api/code_flow_lane_boot.go): OFF keeps the core
// forward and never calls source; ON serves locally through core
// structure-inventory mount on the dedicated code-content reader
// pool, or answers core own store-unavailable 503 over a
// nil-reader mount when a piece is missing; invalid stores
// configuration refuses the boot.
func applyCodeStructureInventoryCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeStructureInventoryComputeEnabled(getenv)
	srv.WithCodeStructureInventoryCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code-structure inventory compute (%s): %w", api.CodeStructureInventoryComputeEnvVar, err)
	}
	handler, herr := buildCodeStructureInventoryHandler(stores)
	if herr != nil {
		return fmt.Errorf("eshu-api: code-structure inventory compute (%s): %w", api.CodeStructureInventoryComputeEnvVar, herr)
	}
	srv.WithCodeStructureInventoryHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	if len(missing) > 0 {
		log.Error("code-structure inventory compute is on but the lane is unconfigured",
			"flag", api.CodeStructureInventoryComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code-structure inventory compute lane wired",
		"flag", api.CodeStructureInventoryComputeEnvVar,
		"request_budget_ms", api.CodeStructureInventoryRequestBudget.Milliseconds())
	return nil
}
