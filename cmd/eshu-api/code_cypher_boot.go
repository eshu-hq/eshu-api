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

// errCodeCypherGraphUnopened refuses the boot when the shared stores
// graph handle yields no reader: mounting nil would move the failure
// into request time (see buildCodeCypherHandler in
// api/code_cypher_compute.go).
var errCodeCypherGraphUnopened = errors.New("eshu-api: code-cypher compute needs an opened graph reader")

// applyCodeCypherCompute reads the cypher compute flag once at boot
// (satellite eshu-hq/eshu-api#376) and wires the lane over the shared
// code-stores runtime (code_stores_boot.go), following the code-flow
// lane boot shape (code_flow_lane_boot.go): OFF keeps the core forward
// and never calls source; ON serves locally through core's cypher
// mount on the already-opened shared graph, or leaves the handler
// slot empty and the lane answers the dest local 503 naming the
// unconfigured lane when a piece is missing; invalid stores
// configuration refuses the boot.
func applyCodeCypherCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	on := api.CodeCypherComputeEnabled(getenv)
	srv.WithCodeCypherCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code-cypher compute (%s): %w", api.CodeCypherComputeEnvVar, err)
	}
	if len(missing) != 0 || stores == nil || stores.graph == nil {
		if len(missing) == 0 {
			missing = []string{"code stores graph (unopened)"}
		}
		log.Error("code-cypher compute is on but the lane is unconfigured",
			"flag", api.CodeCypherComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	query := stores.graph.Reader()
	if query == nil {
		return fmt.Errorf("eshu-api: code-cypher compute (%s): %w", api.CodeCypherComputeEnvVar, errCodeCypherGraphUnopened)
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeCypher(mux, coreserve.CodeCypherDeps{Neo4j: query}); err != nil {
		return fmt.Errorf("eshu-api: code-cypher compute (%s): %w", api.CodeCypherComputeEnvVar, err)
	}
	srv.WithCodeCypherHandler(wrapCoreAuthWithUnified(stores.unifiedAuth(), mux))
	log.Info("code-cypher compute lane wired",
		"flag", api.CodeCypherComputeEnvVar,
		"request_budget_ms", api.CodeCypherRequestBudget.Milliseconds())
	return nil
}
