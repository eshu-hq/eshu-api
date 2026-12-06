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

// Shared boot wiring for the code language-query dark lane (epic
// #69), mirroring the code-flow lane apply
// (cmd/eshu-api/code_flow_lane_boot.go) over the shared code
// stores runtime (code_stores_boot.go) instead of a lane-owned
// reader runtime: a lane is its flag, its two server setters,
// and its log/error names. The lane owns no pool, no connector,
// and no config: the shared stores runtime opens the content
// pool once (with its boot schema probe), and this lane mounts
// core's language-query route over coreserve.NewCodeContentReader
// on the shared pool with the operator logger and the telemetry
// instruments from the same laneTelemetry chain the base runtime
// used (codeStoresRuntime.tel, retained by its build).
//
//   - OFF (default): only the flag is read and the route keeps
//     its core forward; the stores runtime is never called.
//   - ON with a missing piece (no content DSN, a probe that did
//     not pass, a failed graph verify): one error-level line
//     names the missing pieces. A nil lane handler answers the
//     dest local 503 (the base degrade posture), never a
//     forward; a mount over a nil content pool answers the
//     dest-synthesized local 503, never a forward. The boot
//     continues.
//   - ON with invalid stores configuration or a primary-line
//     overflow: the boot refuses (from the shared runtime).
//   - ON with the stores: the lane serves locally through core's
//     language-query mount on the shared content reader pool.
func applyCodeLanguageQueryCompute(srv *api.Server, getenv func(string) string, rt *codeStoresRuntime, log *slog.Logger) error {
	const name = "code language-query"
	on := api.CodeLanguageQueryComputeEnabled(getenv)
	srv.WithCodeLanguageQueryCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	handler, missing, err := codeLanguageQueryLaneHandler(rt)
	if err != nil {
		return fmt.Errorf("eshu-api: %s compute (%s): %w", name, api.CodeLanguageQueryComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeLanguageQueryHandler(wrapCoreAuthWithUnified(rt.unifiedAuth(), handler))
	}
	if len(missing) > 0 {
		log.Error(name+" compute is on but the lane is unconfigured",
			"flag", api.CodeLanguageQueryComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info(name+" compute lane wired",
		"flag", api.CodeLanguageQueryComputeEnvVar,
		"request_budget_ms", api.CodeLanguageQueryRequestBudget.Milliseconds())
	return nil
}

// codeLanguageQueryLaneHandler asks the shared stores runtime for
// the stores and mounts the language-query lane over them,
// returning the lane handler, or the missing pieces, or the boot
// refusal. It never returns a nil handler without a missing
// piece: a nil handler is the base degrade posture (the dest
// local 503), and a mount over a nil content pool answers the
// dest-synthesized local 503. The lane build itself cannot fail or
// return nil (its mount errors only on a nil mux, which the fresh
// build mux never is), so only the source refusal and the missing
// stores legs branch here.
func codeLanguageQueryLaneHandler(rt *codeStoresRuntime) (http.Handler, []string, error) {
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
	return buildCodeLanguageQueryHandler(stores, rt.log, instruments), missing, nil
}

// buildCodeLanguageQueryHandler mounts core's language-query route
// over core's content reader on the shared stores' content pool:
// the v0.8.0 code lane over the content pool. A nil stores (or a
// nil content pool inside it) yields core's literal-nil reader:
// the route still mounts and answers the dest-synthesized
// local 503. Neo4j stays nil and Profile stays empty
// (the handler normalizes it itself), so only canonical
// repository ids resolve — the census selector restriction.
// Logger is the boot operator logger and instruments the lane
// telemetry's instruments both retained by the shared stores
// runtime; both nil-tolerated by core.
func buildCodeLanguageQueryHandler(stores *codeStores, logger *slog.Logger, instruments *coreserve.Instruments) http.Handler {
	var db *sql.DB
	if stores != nil {
		db = stores.contentDB
	}
	mux := http.NewServeMux()
	// MountLanguageQuery fails only on a nil mux (pinned coreserve
	// v0.8.0, core internal/query/language/query_mount.go); the mux
	// above is freshly made, so the mount cannot fail and there is
	// no error leg to false-green on (same posture as the api lane
	// build). TestMountLanguageQueryNilMuxContract pins that
	// contract hermetically.
	_ = coreserve.MountLanguageQuery(mux, coreserve.LanguageQueryDeps{
		Content:     coreserve.NewCodeContentReader(db, instruments),
		Logger:      logger,
		Instruments: instruments,
	})
	return mux
}
