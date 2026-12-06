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

// errCodeVisualizeGraphUnopened refuses the boot when the shared stores
// graph handle yields no reader: mounting nil would move the failure
// into request time (see buildCodeVisualizeHandler in
// api/code_visualize_compute.go).
var errCodeVisualizeGraphUnopened = errors.New("eshu-api: code-visualize compute needs an opened graph reader")

// applyCodeVisualizeCompute reads the visualize compute flag once at boot
// (satellite eshu-hq/eshu-api#398) and wires the lane over the shared
// code-stores runtime (code_stores_boot.go), following the code-cypher
// lane boot shape (code_cypher_boot.go, #376): OFF keeps the core forward
// and never calls source; ON serves locally through core's visualize
// mount on the already-opened shared graph, or leaves the handler
// slot empty and the lane answers the dest local 503 naming the
// unconfigured lane when a piece is missing; invalid stores
// configuration refuses the boot.
func applyCodeVisualizeCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeVisualizeComputeEnabled(getenv)
	srv.WithCodeVisualizeCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code-visualize compute (%s): %w", api.CodeVisualizeComputeEnvVar, err)
	}
	if len(missing) != 0 || stores == nil || stores.graph == nil {
		if len(missing) == 0 {
			missing = []string{"code stores graph (unopened)"}
		}
		log.Error("code-visualize compute is on but the lane is unconfigured",
			"flag", api.CodeVisualizeComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	query := stores.graph.Reader()
	if query == nil {
		return fmt.Errorf("eshu-api: code-visualize compute (%s): %w", api.CodeVisualizeComputeEnvVar, errCodeVisualizeGraphUnopened)
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeVisualize(mux, coreserve.CodeCypherDeps{Neo4j: query}); err != nil {
		return fmt.Errorf("eshu-api: code-visualize compute (%s): %w", api.CodeVisualizeComputeEnvVar, err)
	}
	srv.WithCodeVisualizeHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), mux))
	log.Info("code-visualize compute lane wired",
		"flag", api.CodeVisualizeComputeEnvVar,
		"request_budget_ms", api.CodeVisualizeRequestBudget.Milliseconds())
	return nil
}
