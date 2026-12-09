// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Wave 2B read route mirrored at go/coreserve v0.9.13 (parent
// 9759df51a618, Refs eshu-hq/eshu#12405, #12406, eshu-hq/eshu-api#838):
// one graph-only read route mounted behind the existing
// ESHU_API_IMPACT_COMPUTE lane with zero new environment flags and
// zero new PostgreSQL pools or grants:
//
//   - GET /api/v0/security/findings (family "security"):
//     lists materialized CloudSecurityFinding nodes coalesced across
//     cloud security feeds from Neo4j via s.impactLibrary with
//     needsDB=false (graph-only).
//
// POST /api/v0/impact/host-blast-radius (already mounted in
// api/coreserve_v0912_routes.go) also gains its 7th
// active_security_findings section at go/coreserve v0.9.13 without
// adding a new route or PostgreSQL grant.
//
// Keeping this entry in its own table preserves the frozen W5
// impactWave table (api/impact_wave.go), v0911ReadRoutes, and
// v0912ReadRoutes untouched while participating in route_table.golden
// and spec_scope bijection proofs.

const securityFindingsPath = "/api/v0/security/findings"

type v0913ReadRoute struct {
	Method string
	Path   string
	Family string
}

var v0913ReadRoutes = []v0913ReadRoute{
	{Method: http.MethodGet, Path: securityFindingsPath, Family: "security"},
}

// registerV0913ReadRoutes mounts the #12405/#12406 cloud security
// findings read route (with its trailing-slash twin) behind
// impactReadGate ahead of the /api/ catch-all fallback.
func (s *Server) registerV0913ReadRoutes(mux *http.ServeMux) {
	for _, entry := range v0913ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.impactReadGate(s.v0913ReadTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) v0913ReadTerminal(entry v0913ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case securityFindingsPath:
		return s.serveSecurityFindingsRouted
	default:
		return s.serveImpactTerminated
	}
}

func (s *Server) serveSecurityFindingsRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveSecurityFindingsLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

func (s *Server) serveSecurityFindingsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}
