// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Impact L5 change-surface quartet (epic #69, census
// docs/decisions/impact-census.md L5 + Grouping): the four
// routes of one handler family flip to the local lane behind
// the same flag and selector as the pilot and L4 leaves
// (api/impact_compute.go). Each route keeps the pilot's
// two-branch shape — OFF is the untouched core forward, ON is
// serveImpactLocalAs over the library mux — so the census can
// certify each ON closure core-free per route. #416 is graph
// only; the PG-legged siblings (#417, #423, #420) additionally
// ride the impact reader (dbReady, internal/impactread) and
// land in this file in that order. #420 is pure shaping over
// the #423 payload and cannot flip before it.

const (
	// impactChangeSurfacePath is #416 (graph only: resolver +
	// per-depth traversal, no content legs).
	impactChangeSurfacePath = "/api/v0/impact/change-surface"
	// impactChangeSurfaceInvestigatePath is #417 (hybrid:
	// conditional content legs over the impact reader, then
	// the same resolver + traversal as #416).
	impactChangeSurfaceInvestigatePath = "/api/v0/impact/change-surface/investigate"
	// impactPreChangePath is #423 (hybrid, the #417 subset:
	// FetchCodeSurface legs + resolver + traversal; refs are
	// echoed only).
	impactPreChangePath = "/api/v0/impact/pre-change"
	// impactDeveloperChangePlanPath is #420 (pure shaping
	// over the #423 payload; developer_intent never reaches a
	// store, so it rides the same dbReady gate).
	impactDeveloperChangePlanPath = "/api/v0/impact/developer-change-plan"
)

// serveImpactChangeSurfaceRouted is the #416 flag switch.
func (s *Server) serveImpactChangeSurfaceRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactChangeSurfaceLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactChangeSurfaceLocal terminates one shared-key
// change-surface POST locally with zero core contact.
func (s *Server) serveImpactChangeSurfaceLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

// serveImpactChangeSurfaceInvestigateRouted is the #417 flag switch.
func (s *Server) serveImpactChangeSurfaceInvestigateRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactChangeSurfaceInvestigateLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactChangeSurfaceInvestigateLocal terminates one
// shared-key investigate POST locally with zero core contact,
// behind the dbReady gate (its topic and changed-paths legs
// read the content store).
func (s *Server) serveImpactChangeSurfaceInvestigateLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, true)
}

// serveImpactPreChangeRouted is the #423 flag switch.
func (s *Server) serveImpactPreChangeRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactPreChangeLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactPreChangeLocal terminates one shared-key
// pre-change POST locally with zero core contact, behind the
// dbReady gate.
func (s *Server) serveImpactPreChangeLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, true)
}

// serveImpactDeveloperChangePlanRouted is the #420 flag switch.
func (s *Server) serveImpactDeveloperChangePlanRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactDeveloperChangePlanLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactDeveloperChangePlanLocal terminates one shared-key
// developer-change-plan POST locally with zero core contact,
// behind the dbReady gate (it reuses the #423 read subset).
func (s *Server) serveImpactDeveloperChangePlanLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, true)
}
