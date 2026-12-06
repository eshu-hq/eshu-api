// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
)

// applyCodeDivergenceInvestigateCompute reads the investigate
// compute flag once at boot (satellite eshu-hq/eshu-api#381) and
// wires the lane over the shared code stores
// (cmd/eshu-api/code_stores_boot.go): OFF (default) keeps the
// core forward and never calls source; ON serves locally through
// core's investigate mount on the stores' graph backend, content
// pool, and graph reader, or answers the dest-synthesized local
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
		srv.WithCodeDivergenceInvestigateHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
	}
	if stores == nil {
		missing = append(missing, "code stores (source returned none)")
	} else if handler == nil && len(missing) == 0 {
		// The lane builder refuses a nil graph with nil, and the
		// mount refuses a nil mux the same way: a nil lane handler
		// is never wired silently, exactly as the compare lane
		// guards (cmd/eshu-api/code_call_chain_compare_boot.go).
		missing = []string{"code-divergence investigate handler (mount returned none)"}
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

// buildCodeDivergenceInvestigateHandler mounts the flag-ON lane
// over the shared stores through the api builder the parity tests
// prove (api.NewCodeDivergenceInvestigateHandler), so boot and
// tests share one mount site and one profile. A nil stores or a
// nil graph (a failed verify degrades the stores to a nil handle)
// builds nothing, so the lane answers the dest local 503 and
// never forwards.
func buildCodeDivergenceInvestigateHandler(stores *codeStores) (http.Handler, error) {
	if stores == nil || stores.graph == nil {
		return nil, nil
	}
	handler, err := api.NewCodeDivergenceInvestigateHandler(stores.contentDB, stores.graph.Backend(), stores.graph.Reader())
	if err != nil {
		return nil, fmt.Errorf("mount code-divergence investigate: %w", err)
	}
	return handler, nil
}
