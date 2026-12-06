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

// Shared boot wiring for the code-topics-investigate dark lane (epic
// #69, satellite eshu-hq/eshu-api#397), mirroring the code-flow lane
// apply (cmd/eshu-api/code_flow_lane_boot.go) over the shared code
// stores source (code_stores_boot.go) instead of a lane-owned
// reader runtime: a lane is its flag, its two server setters, and
// its log/error names. The lane owns no pool, no connector, and no
// config: the shared stores runtime opens the content pool once
// (with its boot schema probe), and this lane mounts core's
// topics-investigate route over coreserve.NewCodeContentReader on
// the shared pool — the exact handler
// api.buildCodeTopicsInvestigateHandler mounts (the wire fix),
// over the same least-privilege content pool and union grant
// manifest as the secrets lane.
//
//   - OFF (default): only the flag is read and the route keeps
//     its core forward; source is never called.
//   - ON with a missing piece (no content DSN, a probe that did
//     not pass, a failed graph verify): one error-level line
//     names the missing pieces. A nil lane handler answers the
//     dest local 503 (the base degrade posture), never a
//     forward; a mount over a nil content pool answers core's
//     own store-unavailable 503, never a forward. The boot
//     continues.
//   - ON with invalid stores configuration or a primary-line
//     overflow: the boot refuses (from the shared source).
//   - ON with the stores: the lane serves locally through core's
//     topics-investigate mount on the shared content reader pool.
func applyCodeTopicsInvestigateCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	const name = "code-topics investigate"
	on := api.CodeTopicsInvestigateComputeEnabled(getenv)
	srv.WithCodeTopicsInvestigateCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	handler, missing, err := codeTopicsInvestigateLaneHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: %s compute (%s): %w", name, api.CodeTopicsInvestigateComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeTopicsInvestigateHandler(handler)
	}
	if len(missing) > 0 {
		log.Error(name+" compute is on but the lane is unconfigured",
			"flag", api.CodeTopicsInvestigateComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info(name+" compute lane wired",
		"flag", api.CodeTopicsInvestigateComputeEnvVar,
		"request_budget_ms", api.CodeTopicsInvestigateRequestBudget.Milliseconds())
	return nil
}

// codeTopicsInvestigateLaneHandler asks the shared stores source
// for the stores and mounts the topics-investigate lane over them,
// returning the lane handler, or the missing pieces, or the boot
// refusal. It never returns a nil handler without a missing piece:
// a nil handler is the base degrade posture (the dest local 503),
// and a mount over a nil content pool answers core's own
// store-unavailable 503.
func codeTopicsInvestigateLaneHandler(source codeStoresSource) (http.Handler, []string, error) {
	if source == nil {
		return nil, []string{"code stores (no source in this build)"}, nil
	}
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return nil, nil, err
	}
	if stores == nil {
		return nil, append(missing, "code stores (source returned none)"), nil
	}
	handler, err := buildCodeTopicsInvestigateHandler(stores)
	if err != nil {
		return nil, nil, err
	}
	if handler == nil {
		return nil, append(missing, "code-topics investigate handler (mount returned none)"), nil
	}
	return wrapCoreAuthWithUnified(stores.unifiedAuth(), handler), missing, nil
}

// buildCodeTopicsInvestigateHandler mounts core's
// topics-investigate route over core's content reader on the shared
// stores' content pool: the same mount the api package wires as the
// flag-ON terminal (api/code_topics_investigate_compute.go). A nil
// stores (or a nil content pool inside it) yields core's
// literal-nil reader: the route still mounts and answers core's
// own store-unavailable 503. Neo4j stays nil and Profile zero (the
// mount defaults it to production), so only canonical repository
// ids resolve — the census selector restriction.
func buildCodeTopicsInvestigateHandler(stores *codeStores) (http.Handler, error) {
	var db *sql.DB
	if stores != nil {
		db = stores.contentDB
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeTopicInvestigation(mux, coreserve.CodeInvestigationDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		return nil, fmt.Errorf("mount code-topics investigate: %w", err)
	}
	return mux, nil
}
