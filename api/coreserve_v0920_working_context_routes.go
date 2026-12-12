// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Wave 2-B repository working-context read route mirrored at go/coreserve
// v0.9.20 (parent b3d7889ec1ab, Refs eshu-hq/eshu#12639, #12644, #12645,
// #12672): one graph-only GET mounted behind the existing
// ESHU_API_REPOSITORIES_COMPUTE lane with zero new environment flags and
// zero new PostgreSQL pools or grants:
//
//   - GET /api/v0/repositories/{repo_id}/working-context (family
//     "repositories"): returns the bounded (<10,240 bytes) repository
//     working context (GitOps, Crossplane platform providers/consumers,
//     CI/CD, package/Terraform deps, canonical environments, reverse
//     dependents, risk tier) from Neo4j via s.repositoriesLibrary with
//     needsDB=false (graph-only; selector resolution falls back cleanly to
//     Neo4j when Content is nil).
//
// Keeping this entry in its own table leaves the frozen D4, story, and
// v0911..v0920 Wave 3 tables untouched while participating in
// route_table.golden and spec_scope bijection proofs.

const repositoriesWorkingContextPath = "/api/v0/repositories/{repo_id}/working-context"

var v0920WorkingContextRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: repositoriesWorkingContextPath, Family: "repositories"},
}

// registerV0920WorkingContextRoutes mounts GET
// /api/v0/repositories/{repo_id}/working-context (with its trailing-slash
// twin) behind d4ReadGate ahead of the /api/ catch-all fallback.
func (s *Server) registerV0920WorkingContextRoutes(mux *http.ServeMux) {
	gated := s.instrumented(viaNative, s.d4ReadGate(http.HandlerFunc(s.serveRepositoriesWorkingContextRouted)))
	for _, entry := range v0920WorkingContextRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) serveRepositoriesWorkingContextRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesWorkingContextLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesWorkingContextLocal serves GET
// /api/v0/repositories/{repo_id}/working-context locally over the shared
// repositories library mux with needsDB=false (graph-only). Claimed by
// TestZeroCore_V0920WorkingContextRoute: its call graph reaches zero core
// sinks.
func (s *Server) serveRepositoriesWorkingContextLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, false)
}
