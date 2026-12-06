// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// applyCodeDeadCodeInvestigateCompute reads the dead-code
// investigate compute flag once at boot (satellite
// eshu-hq/eshu-api#379) and wires the lane over the shared code
// stores (cmd/eshu-api/code_stores_boot.go), following the
// code-flow lane shape (code_flow_lane_boot.go): OFF keeps the core
// forward and never calls source; ON serves shared-key callers
// locally through core's dead-code investigate mount on the
// dedicated content pool with the shared graph reader on the Neo4j
// leg, or answers the dest local 503 over the unconfigured lane
// when a piece is missing; invalid stores configuration refuses
// the boot.
func applyCodeDeadCodeInvestigateCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.DeadCodeInvestigateComputeEnabled(getenv)
	srv.WithDeadCodeInvestigateCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code dead-code investigate compute (%s): %w", api.DeadCodeInvestigateComputeEnvVar, err)
	}
	if len(missing) == 0 && (stores == nil || stores.contentDB == nil) {
		missing = []string{"code stores (dead-code investigate content pool missing)"}
	}
	if len(missing) > 0 {
		// No handler attaches: the lane answers its own
		// unconfigured 503 ("dead-code investigate compute is
		// not configured") and never forwards. The mount cannot
		// serve this posture: core's investigate handler
		// dereferences a nil content store instead of failing
		// closed, so a nil-content mount is never built. The
		// boot continues.
		log.Error("code dead-code investigate compute is on but the lane is unconfigured",
			"flag", api.DeadCodeInvestigateComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	handler, err := buildCodeDeadCodeInvestigateHandler(stores)
	if err != nil {
		return fmt.Errorf("eshu-api: code dead-code investigate compute (%s): %w", api.DeadCodeInvestigateComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithDeadCodeInvestigateHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	}
	log.Info("code dead-code investigate compute lane wired",
		"flag", api.DeadCodeInvestigateComputeEnvVar,
		"request_budget_ms", api.DeadCodeInvestigateRequestBudget.Milliseconds())
	return nil
}

// buildCodeDeadCodeInvestigateHandler mounts core's dead-code
// investigate route over wired stores: the content reader on the
// opened content pool and the shared graph reader on the Neo4j leg
// — graph.Reader(), which is nil-safe (a nil handle returns a
// literal nil interface), instead of the literal nil the lane tests
// mount with. A nil content pool is a build error, never a mount:
// core's investigate handler dereferences a nil content store
// instead of failing closed.
func buildCodeDeadCodeInvestigateHandler(stores *codeStores) (http.Handler, error) {
	if stores == nil || stores.contentDB == nil {
		return nil, errors.New("code dead-code investigate stores have no content pool")
	}
	var neo4j coreserve.GraphQuery
	if stores.graph != nil {
		neo4j = stores.graph.Reader()
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDeadCodeInvestigate(mux, coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(stores.contentDB, nil),
		Neo4j:   neo4j,
	}); err != nil {
		return nil, fmt.Errorf("mount code dead-code investigate: %w", err)
	}
	return mux, nil
}
