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
		srv.WithCodeDivergenceFindingsHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), handler))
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

// buildCodeDivergenceFindingsHandler mounts the flag-ON lane
// over the shared stores through the api builder the parity tests
// prove (api.NewCodeDivergenceFindingsHandler), so boot and
// tests share one mount site and one profile. A nil stores
// builds nothing, so the lane answers the local 503 and never
// forwards.
func buildCodeDivergenceFindingsHandler(stores *codeStores) (http.Handler, error) {
	if stores == nil {
		return nil, nil
	}
	handler, err := api.NewCodeDivergenceFindingsHandler(stores.contentDB, stores.graph.Backend(), stores.graph.Reader())
	if err != nil {
		return nil, fmt.Errorf("mount code-divergence findings: %w", err)
	}
	return handler, nil
}
