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

// Shared boot wiring for the code-secrets dark lane (epic #69),
// mirroring the code-flow lane apply
// (cmd/eshu-api/code_flow_lane_boot.go) over the shared code
// stores source (code_stores_boot.go) instead of a lane-owned
// reader runtime: a lane is its flag, its two server setters,
// and its log/error names. The lane owns no pool, no connector,
// and no config: the shared stores runtime opens the content
// pool once (with its boot schema probe), and this lane mounts
// core's secrets route over coreserve.NewCodeContentReader on
// the shared pool.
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
//     secrets mount on the shared content reader pool.
func applyCodeSecretsCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	const name = "code secrets"
	on := api.CodeSecretsComputeEnabled(getenv)
	srv.WithCodeSecretsCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	handler, missing, err := codeSecretsLaneHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: %s compute (%s): %w", name, api.CodeSecretsComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeSecretsHandler(handler)
	}
	if len(missing) > 0 {
		log.Error(name+" compute is on but the lane is unconfigured",
			"flag", api.CodeSecretsComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info(name+" compute lane wired",
		"flag", api.CodeSecretsComputeEnvVar,
		"request_budget_ms", api.CodeSecretsRequestBudget.Milliseconds())
	return nil
}

// codeSecretsLaneHandler asks the shared stores source for the
// stores and mounts the secrets lane over them, returning the
// lane handler, or the missing pieces, or the boot refusal. It
// never returns a nil handler without a missing piece: a nil
// handler is the base degrade posture (the dest local 503), and
// a mount over a nil content pool answers core's own
// store-unavailable 503.
func codeSecretsLaneHandler(source codeStoresSource) (http.Handler, []string, error) {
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
	// The mount only fails on a nil mux, which the builder below
	// never passes, so a nil handler here can only mean the mount
	// refused: it maps to missing like the nil pool, and the lane
	// serves the dest local 503.
	handler := buildCodeSecretsHandler(stores)
	if handler == nil {
		return nil, append(missing, "code secrets handler (mount returned none)"), nil
	}
	return wrapCoreAuthWithUnified(stores.unifiedAuth(), handler), missing, nil
}

// buildCodeSecretsHandler mounts core's hardcoded-secrets route
// over core's content reader on the shared stores' content pool:
// the only v0.8.0 code lane over the content pool and the union
// grant manifest. A nil stores (or a nil content pool inside it)
// yields core's literal-nil reader: the route still mounts and
// answers core's own store-unavailable 503. Neo4j stays nil and
// Profile zero (the mount defaults it to production), so only
// canonical repository ids resolve — the census selector
// restriction.
func buildCodeSecretsHandler(stores *codeStores) http.Handler {
	var db *sql.DB
	if stores != nil {
		db = stores.contentDB
	}
	mux := http.NewServeMux()
	reader := coreserve.NewCodeContentReader(db, nil)
	if err := coreserve.MountCodeHardcodedSecrets(mux, coreserve.CodeHardcodedSecretsDeps{
		Content: reader,
	}); err != nil {
		return nil
	}
	return mux
}
