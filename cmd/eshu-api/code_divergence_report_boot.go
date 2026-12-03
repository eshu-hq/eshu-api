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

// Shared boot wiring for the code divergence-report dark lane (epic
// #69), mirroring the code-flow lane apply
// (cmd/eshu-api/code_flow_lane_boot.go) over the shared code
// stores runtime (code_stores_boot.go) instead of a lane-owned
// reader runtime: a lane is its flag, its two server setters,
// and its log/error names. The lane owns no pool, no connector,
// and no config: the shared stores runtime opens the graph handle
// once (with its connectivity verify) and the content pool once
// (with its boot schema probe), and this lane mounts core's
// divergence-report route over the graph backend plus
// coreserve.NewCodeContentReader on the shared pool with the
// telemetry instruments from the same laneTelemetry chain the
// base runtime used (codeStoresRuntime.tel, retained by its
// build).
//
//   - OFF (default): only the flag is read and the route keeps
//     its core forward; the stores runtime is never called.
//   - ON with a missing piece (no content DSN, a probe that did
//     not pass, a failed graph verify): one error-level line
//     names the missing pieces. A nil lane handler answers the
//     dest local 503 (the base degrade posture), never a
//     forward; a mount over a nil content pool answers core's
//     own store-unavailable 503, never a forward. The boot
//     continues.
//   - ON with invalid stores configuration or a primary-line
//     overflow: the boot refuses (from the shared runtime).
//   - ON with the stores: the lane serves locally through core's
//     divergence-report mount on the shared graph backend and
//     content pool.
//
// A nil graph still mounts: the zero GraphBackend resolves to
// GraphBackendNeo4j and a nil graph reader degrades the
// wrapper/outlier tracks to counted suppressions (the lane's
// documented degrade posture, byte-pinned against the direct
// mount), never a forward and never a panic.
func applyCodeDivergenceReportCompute(srv *api.Server, getenv func(string) string, rt *codeStoresRuntime, log *slog.Logger) error {
	const name = "code divergence-report"
	on := api.CodeDivergenceReportComputeEnabled(getenv)
	srv.WithCodeDivergenceReportCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	handler, missing, err := codeDivergenceReportLaneHandler(rt)
	if err != nil {
		return fmt.Errorf("eshu-api: %s compute (%s): %w", name, api.CodeDivergenceReportComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeDivergenceReportHandler(handler)
	}
	if len(missing) > 0 {
		log.Error(name+" compute is on but the lane is unconfigured",
			"flag", api.CodeDivergenceReportComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info(name+" compute lane wired",
		"flag", api.CodeDivergenceReportComputeEnvVar,
		"request_budget_ms", api.CodeDivergenceReportRequestBudget.Milliseconds())
	return nil
}

// codeDivergenceReportLaneHandler asks the shared stores runtime for
// the stores and mounts the divergence-report lane over them,
// returning the lane handler, or the missing pieces, or the boot
// refusal. It never returns a nil handler without a missing
// piece: a nil handler is the base degrade posture (the dest
// local 503), and a mount over a nil content pool answers core's
// own store-unavailable 503.
func codeDivergenceReportLaneHandler(rt *codeStoresRuntime) (http.Handler, []string, error) {
	if rt == nil {
		return nil, []string{"code stores (no source in this build)"}, nil
	}
	_, stores, missing, err := codeStoresHandler(rt.source)
	if err != nil {
		return nil, nil, err
	}
	if stores == nil {
		return nil, append(missing, "code stores (source returned none)"), nil
	}
	var instruments *coreserve.Instruments
	if rt.tel != nil {
		instruments = rt.tel.instruments
	}
	handler, err := buildCodeDivergenceReportHandler(stores, instruments)
	if err != nil {
		return nil, nil, err
	}
	if handler == nil {
		return nil, append(missing, "code divergence-report handler (mount returned none)"), nil
	}
	return handler, missing, nil
}

// buildCodeDivergenceReportHandler mounts core's divergence-report
// route over the shared stores' graph backend plus core's content
// reader on the shared content pool: the v0.8.0 code lane over the
// graph and content stores. The backend comes from the shared
// handle's Backend (zero resolves to GraphBackendNeo4j, as on the
// direct mount); a nil graph reader degrades the wrapper/outlier
// tracks to counted suppressions. A nil content pool mounts
// degraded: the lane answers core's own store-unavailable 503.
// The profile is local_lightweight (mirroring the lane's
// codeDivergenceReportProfile, unexported in api): production has
// no divergence ceiling, so the lane never serves authoritatively.
func buildCodeDivergenceReportHandler(stores *codeStores, instruments *coreserve.Instruments) (http.Handler, error) {
	var db *sql.DB
	var backend coreserve.GraphBackend
	var query coreserve.GraphQuery
	if stores != nil {
		db = stores.contentDB
		if stores.graph != nil {
			backend = stores.graph.Backend()
			query = stores.graph.Reader()
		}
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDivergenceReport(mux, coreserve.CodeDivergenceDeps{
		GraphBackend: backend,
		Content:      coreserve.NewCodeContentReader(db, instruments),
		Neo4j:        query,
		Profile:      coreserve.QueryProfile("local_lightweight"),
	}); err != nil {
		return nil, fmt.Errorf("mount code divergence-report: %w", err)
	}
	return mux, nil
}
