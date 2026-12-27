// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// applyCodeDetectChangesCompute wires POST /api/v0/code/detect-changes over the
// shared Neo4j graph reader and guarded Postgres content pool at boot.
func applyCodeDetectChangesCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	return applyCodeGraphRouteCompute(
		srv, getenv, source, log,
		"code_detect_changes",
		"code-graph detect-changes compute",
		api.CodeDetectChangesRequestBudget.Milliseconds(),
		codequery.MountCodeDetectChanges,
		func(h http.Handler) { srv.WithCodeDetectChangesHandler(h) },
	)
}

// applyCodeRepoMapCompute wires POST /api/v0/code/repo-map over the shared
// Neo4j graph reader and guarded Postgres content pool at boot.
func applyCodeRepoMapCompute(srv *api.Server, getenv func(string) string, source codeStoresSource, log *slog.Logger) error {
	return applyCodeGraphRouteCompute(
		srv, getenv, source, log,
		"code_repo_map",
		"code-graph repo-map compute",
		api.CodeRepoMapRequestBudget.Milliseconds(),
		codequery.MountCodeRepoMap,
		func(h http.Handler) { srv.WithCodeRepoMapHandler(h) },
	)
}

func applyCodeGraphRouteCompute(
	srv *api.Server,
	getenv func(string) string,
	source codeStoresSource,
	log *slog.Logger,
	lane string,
	label string,
	budgetMS int64,
	mount func(*http.ServeMux, codequery.CodeGraphDeps) error,
	attach func(http.Handler),
) error {
	if !codeStoresEnvPresent(getenv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, label); err != nil {
		return err
	}
	handler, missing, err := codeGraphRouteStoresHandler(source, label, log, mount)
	if err != nil {
		return fmt.Errorf("eshu-api: %s: %w", label, err)
	}
	if handler != nil {
		attach(handler)
	}
	if len(missing) > 0 {
		log.Error(label+" lane is unconfigured",
			"lane", lane,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info(label+" lane wired",
		"lane", lane,
		"request_budget_ms", budgetMS)
	return nil
}

func codeGraphRouteStoresHandler(
	source codeStoresSource,
	label string,
	log *slog.Logger,
	mount func(*http.ServeMux, codequery.CodeGraphDeps) error,
) (http.Handler, []string, error) {
	_, stores, missing, err := codeStoresHandler(source)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	if stores == nil {
		return nil, []string{"code stores (source returned none)"}, nil
	}
	reader := stores.graph.Reader()
	if reader == nil {
		return nil, []string{"code stores graph (no reader in this build)"}, nil
	}
	deps := codequery.CodeGraphDeps{
		GraphBackend: stores.graph.Backend(),
		Neo4j:        reader,
		Content:      localquery.NewCodeContentReader(stores.contentDB, nil),
		Profile:      localquery.QueryProfile("production"),
		Logger:       log,
	}
	mux := http.NewServeMux()
	if err := mount(mux, deps); err != nil {
		return nil, []string{label + " mount (mount refused: " + err.Error() + ")"}, nil
	}
	return mux, nil, nil
}
