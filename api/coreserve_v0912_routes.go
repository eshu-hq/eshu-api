// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Wave 2B read routes mirrored at go/coreserve v0.9.12 (parent
// b6c9244e4a0b, tag df64f3773b67, Refs eshu-hq/eshu#12306, #12317,
// #12396): two graph-only read routes mounted behind the existing
// ESHU_API_IMPACT_COMPUTE lane with zero new environment flags and
// zero new PostgreSQL pools or grants:
//
//   - GET /api/v0/security/toxic-combinations (family "security"):
//     lists pre-materialized ToxicCombinationFinding nodes from Neo4j
//     via s.impactLibrary with needsDB=false (graph-only).
//   - POST /api/v0/impact/host-blast-radius (family "impact"):
//     evaluates the bounded EC2 host blast radius dossier (six sections
//     at v0.9.12, seven with active_security_findings at v0.9.13; see
//     api/coreserve_v0913_routes.go) from Neo4j via s.impactLibrary with
//     needsDB=false (graph-only).
//
// Keeping these entries in their own table preserves the frozen W5
// impactWave table (api/impact_wave.go) and v0911ReadRoutes untouched
// while participating in route_table.golden and spec_scope bijection
// proofs.

const (
	securityToxicCombinationsPath = "/api/v0/security/toxic-combinations"
	impactHostBlastRadiusPath     = "/api/v0/impact/host-blast-radius"
)

type v0912ReadRoute struct {
	Method string
	Path   string
	Family string
}

var v0912ReadRoutes = []v0912ReadRoute{
	{Method: http.MethodPost, Path: impactHostBlastRadiusPath, Family: "impact"},
	{Method: http.MethodGet, Path: securityToxicCombinationsPath, Family: "security"},
}

// registerV0912ReadRoutes mounts the #12306/#12396 toxic-combinations
// and host-blast-radius read routes (with trailing-slash twins) behind
// impactReadGate ahead of the /api/ catch-all fallback.
func (s *Server) registerV0912ReadRoutes(mux *http.ServeMux) {
	for _, entry := range v0912ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.impactReadGate(s.v0912ReadTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) v0912ReadTerminal(entry v0912ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case securityToxicCombinationsPath:
		return s.serveSecurityToxicCombinationsRouted
	case impactHostBlastRadiusPath:
		return s.serveImpactHostBlastRadiusRouted
	default:
		return s.serveImpactTerminated
	}
}

func (s *Server) serveSecurityToxicCombinationsRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveSecurityToxicCombinationsLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

func (s *Server) serveSecurityToxicCombinationsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

func (s *Server) serveImpactHostBlastRadiusRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactHostBlastRadiusLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

func (s *Server) serveImpactHostBlastRadiusLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}
