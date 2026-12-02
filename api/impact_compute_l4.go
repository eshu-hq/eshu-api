// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Impact L4 graph-only leaves (epic #69, census
// docs/decisions/impact-census.md): the graph-only routes that
// flip to the local lane behind the same flag and selector as
// the #415 pilot (api/impact_compute.go). Each route keeps the
// pilot's two-branch shape — OFF is the untouched core forward,
// ON is serveImpactLocalAs over the graph-ready library mux —
// so the census can certify each ON closure core-free per
// route. #424 resource-investigation joined in the L4-followup
// once QueryRunner slot acquisition became a bounded wait
// inside the statement budget (arbiter ruling (c)): its 4-wide
// selector fan-out no longer collapses on the shared 4-slot
// pool under overlap (inverted probe in
// api/impact_resource_pool_test.go).

const (
	// impactEntityMapPath is #421 (graph only; scoped-token is
	// NOT supported core-side — no scoped claim is made here).
	impactEntityMapPath = "/api/v0/impact/entity-map"
	// impactContractsPath is #418 (graph only; non-http
	// families answer the deferred empty 200 with no graph
	// call, library-side).
	impactContractsPath = "/api/v0/impact/contracts"
	// impactExplainDependencyPath is #422 (graph only,
	// PathProbe over the same GraphQuery).
	impactExplainDependencyPath = "/api/v0/impact/explain-dependency-path"
	// impactTraceResourceToCodePath is #427 (graph only,
	// PathProbe over the same GraphQuery).
	impactTraceResourceToCodePath = "/api/v0/impact/trace-resource-to-code"
	// impactResourceInvestigationPath is #424 (graph only;
	// 4-wide selector fan-out, then 3-wide sections).
	impactResourceInvestigationPath = "/api/v0/impact/resource-investigation"
)

// serveImpactEntityMapRouted is the #421 flag switch.
func (s *Server) serveImpactEntityMapRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactEntityMapLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactEntityMapLocal terminates one shared-key
// entity-map POST locally with zero core contact.
func (s *Server) serveImpactEntityMapLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

// serveImpactContractsRouted is the #418 flag switch.
func (s *Server) serveImpactContractsRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactContractsLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactContractsLocal terminates one shared-key
// contracts POST locally with zero core contact.
func (s *Server) serveImpactContractsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

// serveImpactExplainDependencyPathRouted is the #422 flag switch.
func (s *Server) serveImpactExplainDependencyPathRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactExplainDependencyPathLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactExplainDependencyPathLocal terminates one
// shared-key explain-dependency-path POST locally with zero
// core contact.
func (s *Server) serveImpactExplainDependencyPathLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

// serveImpactTraceResourceToCodeRouted is the #427 flag switch.
func (s *Server) serveImpactTraceResourceToCodeRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactTraceResourceToCodeLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactTraceResourceToCodeLocal terminates one shared-key
// trace-resource-to-code POST locally with zero core contact.
func (s *Server) serveImpactTraceResourceToCodeLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

// serveImpactResourceInvestigationRouted is the #424 flag switch.
func (s *Server) serveImpactResourceInvestigationRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactResourceInvestigationLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactResourceInvestigationLocal terminates one
// shared-key resource-investigation POST locally with zero
// core contact.
func (s *Server) serveImpactResourceInvestigationLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}
