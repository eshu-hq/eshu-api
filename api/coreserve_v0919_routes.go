// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Batch resource ownership resolution route mirrored at go/coreserve
// v0.9.19 (parent ca144f438a77, tag cd1e1a02e6e6, Refs eshu-hq/eshu#12459,
// #12463): one POST mounted behind the existing ESHU_API_CODEOWNERS_COMPUTE
// lane with zero new environment flags and zero new PostgreSQL pools:
//
//   - POST /api/v0/ownership/resolve (family "codeowners"):
//     resolves 1..100 cloud/OCI resource or repository selectors to owning
//     Git repositories and CODEOWNERS declarations via s.codeowners.library
//     (shared graphread QueryRunner + codeownersread PostgreSQL pool over
//     service-catalog correlations and ingestion_scopes repository catalog).
//
// Keeping this entry in its own table leaves the frozen W8b-narrow and
// v0911..v0918 tables untouched while participating in route_table.golden and
// spec_scope bijection proofs.

const ownershipResolvePath = "/api/v0/ownership/resolve"

var v0919ReadRoutes = []v0914ReadRoute{
	{Method: http.MethodPost, Path: ownershipResolvePath, Family: "codeowners"},
}

// registerV0919ReadRoutes mounts the v0.9.19 resource ownership resolution
// route (with its trailing-slash twin) ahead of the /api/ catch-all fallback,
// behind the W8b-narrow gate used by the codeowners lane.
func (s *Server) registerV0919ReadRoutes(mux *http.ServeMux) {
	gated := s.instrumented(viaNative, s.w8bNarrowReadGate(http.HandlerFunc(s.serveOwnershipResolveRouted)))
	for _, entry := range v0919ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) serveOwnershipResolveRouted(w http.ResponseWriter, r *http.Request) {
	if !s.codeowners.compute {
		s.serveW8bNarrowTerminated(w, r)
		return
	}
	s.serveOwnershipResolveLocal(w, r)
}

// serveOwnershipResolveLocal serves POST /api/v0/ownership/resolve locally
// over the codeowners library mux. Claimed by TestZeroCore_V0919OwnershipClaim:
// its call graph reaches zero core sinks.
func (s *Server) serveOwnershipResolveLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeownersOwnershipLocalAs(w, r, true)
}
