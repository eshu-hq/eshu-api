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

// Shared boot wiring for the code quality-inspect dark lane (epic
// #69), mirroring the code-flow lane apply
// (cmd/eshu-api/code_flow_lane_boot.go) over the shared code
// stores runtime (code_stores_boot.go) instead of a lane-owned
// reader runtime: a lane is its flag, its two server setters,
// and its log/error names. The lane owns no pool, no connector,
// and no config: the shared stores runtime opens the graph handle
// once (with its connectivity verify) and the content pool once
// (with its boot schema probe), and this lane mounts core's
// quality-inspect route over the graph reader plus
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
//     forward; a mount over a nil content pool mounts degraded
//     (selector-only, see buildCodeQualityInspectHandler below),
//     never a forward. The boot continues.
//   - ON with invalid stores configuration or a primary-line
//     overflow: the boot refuses (from the shared runtime).
//   - ON with the stores: the lane serves locally through core's
//     quality-inspect mount on the shared graph reader and
//     content pool.
//
// Upstream has no nil-Neo4j guard: MountCodeQualityInspect
// dispatches on the graph reader without a nil check, so a nil
// graph never reaches the mount — the builder returns nil and
// the lane serves the dest local 503 through the handler-nil
// branch, the lane's existing refusal shape (fail-closed per
// scan, never a forward, never a panic).
func applyCodeQualityInspectCompute(srv *api.Server, getenv func(string) string, rt *codeStoresRuntime, log *slog.Logger) error {
	const name = "code quality-inspect"
	on := api.CodeQualityInspectComputeEnabled(getenv)
	srv.WithCodeQualityInspectCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	handler, missing, err := codeQualityInspectLaneHandler(rt)
	if err != nil {
		return fmt.Errorf("eshu-api: %s compute (%s): %w", name, api.CodeQualityInspectComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeQualityInspectHandler(wrapCoreAuthWithUnified(rt.unifiedAuth(), handler))
	}
	if len(missing) > 0 {
		log.Error(name+" compute is on but the lane is unconfigured",
			"flag", api.CodeQualityInspectComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info(name+" compute lane wired",
		"flag", api.CodeQualityInspectComputeEnvVar,
		"request_budget_ms", api.CodeQualityInspectRequestBudget.Milliseconds())
	return nil
}

// codeQualityInspectLaneHandler asks the shared stores runtime for
// the stores and mounts the quality-inspect lane over them,
// returning the lane handler, or the missing pieces, or the boot
// refusal. It never returns a nil handler without a missing
// piece: a nil handler is the base degrade posture (the dest
// local 503), and a mount over a nil content pool mounts
// degraded (selector-only).
func codeQualityInspectLaneHandler(rt *codeStoresRuntime) (http.Handler, []string, error) {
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
	handler, err := buildCodeQualityInspectHandler(stores, instruments)
	if err != nil {
		return nil, nil, err
	}
	if handler == nil {
		return nil, append(missing, "code quality-inspect handler (mount returned none)"), nil
	}
	return handler, missing, nil
}

// buildCodeQualityInspectHandler mounts core's quality-inspect
// route over the shared stores' graph reader plus core's content
// reader on the shared content pool: the v0.8.0 code lane over
// the graph and content stores. A nil graph (or a nil reader
// from it) never reaches the mount — upstream
// MountCodeQualityInspect dispatches on the reader with no nil
// guard — so the builder returns nil and the lane serves the
// dest local 503. A nil content pool mounts degraded
// (selector-only): the canonical "repo-1" inspect path
// short-circuits the selector and performs no enrichment. The
// profile stays empty (core defaults it to production), so only
// canonical repository ids resolve. Logger is the lane
// telemetry's instruments retained by the shared stores runtime,
// nil-tolerated by core.
func buildCodeQualityInspectHandler(stores *codeStores, instruments *coreserve.Instruments) (http.Handler, error) {
	if stores == nil || stores.graph == nil {
		return nil, nil
	}
	query := stores.graph.Reader()
	if query == nil {
		return nil, nil
	}
	db := stores.contentDB
	mux := http.NewServeMux()
	if err := coreserve.MountCodeQualityInspect(mux, coreserve.CodeGraphScanDeps{
		Neo4j:   query,
		Content: coreserve.NewCodeContentReader(db, instruments),
	}); err != nil {
		return nil, fmt.Errorf("mount code quality-inspect: %w", err)
	}
	return mux, nil
}
