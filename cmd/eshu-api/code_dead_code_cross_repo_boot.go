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

// applyCodeDeadCodeCrossRepoCompute reads the dead-code cross-repo
// compute flag once at boot (satellite eshu-hq/eshu-api#378) and
// wires the lane over the shared code stores
// (cmd/eshu-api/code_stores_boot.go), following the dead-code scan
// lane shape (code_dead_code_boot.go): OFF keeps the core forward
// and never calls source; ON serves shared-key callers locally
// through core's dead-code cross-repo mount on the dedicated
// content pool with the shared graph reader on the Neo4j leg, or
// answers the dest local 503 over the unconfigured lane when a
// piece is missing; invalid stores configuration refuses the boot.
func applyCodeDeadCodeCrossRepoCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.DeadCodeCrossRepoComputeEnabled(getenv)
	srv.WithDeadCodeCrossRepoCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code dead-code cross-repo compute (%s): %w", api.DeadCodeCrossRepoComputeEnvVar, err)
	}
	if len(missing) == 0 && (stores == nil || stores.contentDB == nil) {
		missing = []string{"code stores (dead-code cross-repo content pool missing)"}
	}
	if len(missing) > 0 {
		// No handler attaches: the lane answers its own
		// unconfigured 503 ("dead-code cross-repo compute is not
		// configured") and never forwards. The mount cannot
		// serve this posture: core's cross-repo handler
		// dereferences a nil content store instead of failing
		// closed, so a nil-content mount is never built. The
		// boot continues.
		log.Error("code dead-code cross-repo compute is on but the lane is unconfigured",
			"flag", api.DeadCodeCrossRepoComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	if handler := buildCodeDeadCodeCrossRepoHandler(stores); handler != nil {
		srv.WithDeadCodeCrossRepoHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	}
	log.Info("code dead-code cross-repo compute lane wired",
		"flag", api.DeadCodeCrossRepoComputeEnvVar,
		"request_budget_ms", api.DeadCodeCrossRepoRequestBudget.Milliseconds())
	return nil
}

// buildCodeDeadCodeCrossRepoHandler mounts core's dead-code
// cross-repo route over wired stores: the content reader on the
// opened content pool and the shared graph reader on the Neo4j leg
// — graph.Reader(), which is nil-safe (a nil handle returns a
// literal nil interface), instead of the literal nil the lane
// tests mount with. A nil content pool yields nil, never a mount:
// core's cross-repo handler dereferences a nil content store
// instead of failing closed, so the lane serves the dest local
// 503. The mount itself cannot fail on the builder-owned mux:
// MountCodeDeadCodeCrossRepo fails only on a nil mux (pinned
// coreserve v0.8.0 contract), which the fresh mux above never is.
func buildCodeDeadCodeCrossRepoHandler(stores *codeStores) http.Handler {
	if stores == nil || stores.contentDB == nil {
		return nil
	}
	var neo4j coreserve.GraphQuery
	if stores.graph != nil {
		neo4j = stores.graph.Reader()
	}
	mux := http.NewServeMux()
	// MountCodeDeadCodeCrossRepo fails only on a nil mux (pinned
	// coreserve v0.8.0, "A nil mux is an error and registers
	// nothing"); the mux above is freshly made, so the mount cannot
	// fail and there is no error leg to false-green on (same posture
	// as the language-query lane).
	// TestMountCodeDeadCodeCrossRepoNilMuxContract pins that
	// contract hermetically.
	_ = coreserve.MountCodeDeadCodeCrossRepo(mux, coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(stores.contentDB, nil),
		Neo4j:   neo4j,
	})
	return mux
}
