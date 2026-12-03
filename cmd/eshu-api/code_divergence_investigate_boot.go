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

// applyCodeDivergenceInvestigateCompute reads the investigate
// compute flag once at boot (satellite eshu-hq/eshu-api#381) and
// wires the lane over the shared code stores
// (cmd/eshu-api/code_stores_boot.go): OFF (default) keeps the
// core forward and never calls source; ON serves locally through
// core's investigate mount on the stores' graph backend, content
// pool, and graph reader, or answers core's own store-unavailable
// 503 over a degraded mount when a piece is missing; invalid
// stores configuration refuses the boot.
func applyCodeDivergenceInvestigateCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeDivergenceInvestigateComputeEnabled(getenv)
	srv.WithCodeDivergenceInvestigateCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code-divergence investigate compute (%s): %w", api.CodeDivergenceInvestigateComputeEnvVar, err)
	}
	handler, err := buildCodeDivergenceInvestigateHandler(stores)
	if err != nil {
		return fmt.Errorf("eshu-api: code-divergence investigate compute (%s): %w", api.CodeDivergenceInvestigateComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeDivergenceInvestigateHandler(handler)
	}
	if stores == nil {
		missing = append(missing, "code stores (source returned none)")
	}
	if len(missing) > 0 {
		log.Error("code-divergence investigate compute is on but the lane is unconfigured",
			"flag", api.CodeDivergenceInvestigateComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code-divergence investigate compute lane wired",
		"flag", api.CodeDivergenceInvestigateComputeEnvVar,
		"request_budget_ms", api.CodeDivergenceInvestigateRequestBudget.Milliseconds())
	return nil
}

// buildCodeDivergenceInvestigateHandler mounts core's investigate
// route over the shared stores: the graph backend the handle
// reports (zero resolves to GraphBackendNeo4j, as on the direct
// mount), the content reader over the shared content pool (a nil
// pool keeps the reader nil and the mount answers core's own
// staying fail-closed 503), and the graph reader the
// wrapper/outlier tracks read through (nil degrades those tracks
// to counted suppressions). The profile is the lane's
// local_lightweight tier
// (api/code_divergence_investigate_compute.go). A nil stores
// builds nothing, so the lane answers the local 503 and never
// forwards.
func buildCodeDivergenceInvestigateHandler(stores *codeStores) (http.Handler, error) {
	if stores == nil {
		return nil, nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDivergenceInvestigate(mux, coreserve.CodeDivergenceDeps{
		GraphBackend: stores.graph.Backend(),
		Content:      coreserve.NewCodeContentReader(stores.contentDB, nil),
		Neo4j:        stores.graph.Reader(),
		Profile:      coreserve.QueryProfile("local_lightweight"),
	}); err != nil {
		return nil, fmt.Errorf("mount code-divergence investigate: %w", err)
	}
	return mux, nil
}
