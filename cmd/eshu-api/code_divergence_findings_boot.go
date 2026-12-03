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

// applyCodeDivergenceFindingsCompute reads the findings compute
// flag once at boot (satellite eshu-hq/eshu-api#380) and wires the
// lane over the shared code stores (cmd/eshu-api/code_stores_boot.go):
// OFF (default) keeps the core forward and never calls source;
// ON serves locally through core's findings mount on the stores'
// graph backend, content pool, and graph reader, or answers core's
// own store-unavailable 503 over a degraded mount when a piece is
// missing; invalid stores configuration refuses the boot.
func applyCodeDivergenceFindingsCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeDivergenceFindingsComputeEnabled(getenv)
	srv.WithCodeDivergenceFindingsCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code-divergence findings compute (%s): %w", api.CodeDivergenceFindingsComputeEnvVar, err)
	}
	handler, err := buildCodeDivergenceFindingsHandler(stores)
	if err != nil {
		return fmt.Errorf("eshu-api: code-divergence findings compute (%s): %w", api.CodeDivergenceFindingsComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeDivergenceFindingsHandler(handler)
	}
	if stores == nil {
		missing = append(missing, "code stores (source returned none)")
	}
	if len(missing) > 0 {
		log.Error("code-divergence findings compute is on but the lane is unconfigured",
			"flag", api.CodeDivergenceFindingsComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code-divergence findings compute lane wired",
		"flag", api.CodeDivergenceFindingsComputeEnvVar,
		"request_budget_ms", api.CodeDivergenceFindingsRequestBudget.Milliseconds())
	return nil
}

// buildCodeDivergenceFindingsHandler mounts core's findings route
// over the shared stores: the graph backend the handle reports
// (zero resolves to GraphBackendNeo4j, as on the direct mount),
// the content reader over the shared content pool (a nil pool
// keeps the reader nil and the mount answers core's own staying
// fail-closed 503), and the graph reader the wrapper/outlier
// tracks read through (nil degrades those tracks to counted
// suppressions). The profile is the lane's local_lightweight tier
// (api/code_divergence_findings_compute.go). A nil stores builds
// nothing, so the lane answers the local 503 and never forwards.
func buildCodeDivergenceFindingsHandler(stores *codeStores) (http.Handler, error) {
	if stores == nil {
		return nil, nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDivergenceFindings(mux, coreserve.CodeDivergenceDeps{
		GraphBackend: stores.graph.Backend(),
		Content:      coreserve.NewCodeContentReader(stores.contentDB, nil),
		Neo4j:        stores.graph.Reader(),
		Profile:      coreserve.QueryProfile("local_lightweight"),
	}); err != nil {
		return nil, fmt.Errorf("mount code-divergence findings: %w", err)
	}
	return mux, nil
}
