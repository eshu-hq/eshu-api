// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Wave 2-D / Wave C ecosystem dependency-graph read route mirrored at go/coreserve
// v0.9.20 (parent 9689dd0a2706, Refs eshu-hq/eshu#12639, #12675, #12685, #12697, #12711):
// one bounded GET mounted behind the existing ESHU_API_ECOSYSTEM_COMPUTE
// lane with zero new environment flags and zero new PostgreSQL pools or
// grants:
//
//   - GET /api/v0/ecosystem/dependency-graph (family "infra"): returns one
//     bounded keyset page of the ecosystem dependency graph
//     (scope=platform|connected|all, match globs, include_summaries,
//     include_edges, org, include_stubs, verbs, exclude_tools, limit,
//     cursor) from Neo4j via s.ecosystem.library, enriching compact
//     content summaries in one batch read through coreserve's
//     InfraHandler.EcosystemSummaries when a probed PostgreSQL content
//     reader is configured on the mux and omitting summary fields cleanly
//     when DB is nil.
//
// Keeping this entry in its own table leaves the frozen D4 and
// v0911..v0920 Wave 3 / Wave 2-B tables untouched while participating in
// route_table.golden and spec_scope bijection proofs.

const ecosystemDependencyGraphPath = "/api/v0/ecosystem/dependency-graph"

var v0920EcosystemDependencyGraphRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: ecosystemDependencyGraphPath, Family: "infra"},
}

// registerV0920EcosystemDependencyGraphRoutes mounts GET
// /api/v0/ecosystem/dependency-graph (with its trailing-slash twin) behind
// d4ReadGate ahead of the /api/ catch-all fallback.
func (s *Server) registerV0920EcosystemDependencyGraphRoutes(mux *http.ServeMux) {
	gated := s.instrumented(viaNative, s.d4ReadGate(http.HandlerFunc(s.serveEcosystemRouted)))
	for _, entry := range v0920EcosystemDependencyGraphRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}
