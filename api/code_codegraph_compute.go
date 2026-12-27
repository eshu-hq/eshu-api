// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// Hosted code-graph change-impact (POST /api/v0/code/detect-changes) and
// architectural repository map (POST /api/v0/code/repo-map) compute lanes.
// Both lanes execute in-process over the opened Neo4j graph reader and guarded
// Postgres content pool using canonical wirecontract/codegraph DTOs and hosted
// TruthEnvelope metadata.

const (
	codeDetectChangesPath = "/api/v0/code/detect-changes"
	codeRepoMapPath       = "/api/v0/code/repo-map"

	// CodeDetectChangesRequestBudget bounds one hosted detect-changes call end to end.
	CodeDetectChangesRequestBudget = codeFlowLocalBudget
	// CodeRepoMapRequestBudget bounds one hosted repo-map call end to end.
	CodeRepoMapRequestBudget = codeFlowLocalBudget

	codeDetectChangesBudgetMessage       = "eshu-api: the code-graph detect-changes compute library did not answer within the request budget; retry"
	codeDetectChangesUnconfiguredMessage = "eshu-api: code-graph detect-changes compute is not configured"

	codeRepoMapBudgetMessage       = "eshu-api: the code-graph repo-map compute library did not answer within the request budget; retry"
	codeRepoMapUnconfiguredMessage = "eshu-api: code-graph repo-map compute is not configured"
)

// WithCodeDetectChangesHandler attaches h as the local handler for
// POST /api/v0/code/detect-changes and returns the server for chaining.
func (s *Server) WithCodeDetectChangesHandler(h http.Handler) *Server {
	s.codeDetectChangesHandler = h
	return s
}

// WithCodeRepoMapHandler attaches h as the local handler for
// POST /api/v0/code/repo-map and returns the server for chaining.
func (s *Server) WithCodeRepoMapHandler(h http.Handler) *Server {
	s.codeRepoMapHandler = h
	return s
}

func codeDetectChangesHandler(backend localquery.GraphBackend, deps codequery.CodeGraphDeps) http.Handler {
	deps.GraphBackend = backend
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := codequery.MountCodeDetectChanges(mux, deps); err != nil {
		return nil
	}
	return mux
}

func codeRepoMapHandler(backend localquery.GraphBackend, deps codequery.CodeGraphDeps) http.Handler {
	deps.GraphBackend = backend
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := codequery.MountCodeRepoMap(mux, deps); err != nil {
		return nil
	}
	return mux
}

func (s *Server) serveCodeDetectChangesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeDetectChangesLocalAs(w, r, true)
}

func (s *Server) serveCodeDetectChangesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeDetectChangesHandler, authorizeCodeGraphSharedKey, codeGraphFamilyDenyMessage, codeDetectChangesBudgetMessage, codeDetectChangesUnconfiguredMessage)
}

func (s *Server) serveCodeRepoMapLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeRepoMapLocalAs(w, r, true)
}

func (s *Server) serveCodeRepoMapLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveCodeStoresLocalAs(w, r, allScopes, s.codeRepoMapHandler, authorizeCodeGraphSharedKey, codeGraphFamilyDenyMessage, codeRepoMapBudgetMessage, codeRepoMapUnconfiguredMessage)
}
