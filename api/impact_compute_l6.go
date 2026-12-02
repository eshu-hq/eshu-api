// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Impact L6 trace-exposure-path (epic #69, census
// docs/decisions/impact-census.md #426): the PG-anchor leaf
// flips to the local lane behind the same flag and selector
// as the pilot, L4, and L5 leaves (api/impact_compute.go). It
// keeps the pilot's two-branch shape — OFF is the untouched
// core forward, ON is serveImpactLocalAs over the library mux
// — so the census can certify the ON closure core-free. The
// handler resolves its source entity from the content store
// before any graph read, so the route rides the impact reader
// (dbReady, internal/impactread) like the PG-legged quartet
// routes; its content columns are already in that reader's
// grant census (GetEntityContent and the exact-name resolve
// over content_entities).

// impactTraceExposurePathPath is #426 (hybrid PG-anchor +
// graph: GetEntityContent or exact-candidate resolve, then the
// bounded CALLS traversal; no PathProbe/RunSingle).
const impactTraceExposurePathPath = "/api/v0/impact/trace-exposure-path"

// serveImpactTraceExposurePathRouted is the #426 flag switch.
func (s *Server) serveImpactTraceExposurePathRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactTraceExposurePathLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactTraceExposurePathLocal terminates one shared-key
// trace-exposure-path POST locally with zero core contact,
// behind the dbReady gate.
func (s *Server) serveImpactTraceExposurePathLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, true)
}
