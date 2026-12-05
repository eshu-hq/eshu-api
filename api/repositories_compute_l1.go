// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Repositories L1 PG reads (epic #69, repositories wave, census
// docs/decisions/repositories-census.md L1): the first two
// flipped routes. Both are Postgres-legged behind the same flag
// and picker as the L0 vehicle (api/repositories_compute.go),
// so the census can certify each ON closure core-free per
// route. #257 needs Graph (page resolve, dependency evidence,
// group decoration) and DB (selection + retirement annotation);
// #264 needs Graph (selector resolution, repository ref) and DB
// (the freshness composite: tombstone, resolve, generation,
// stage counts, shared pending, webhook, selection). Each route
// keeps the impact shape: OFF is the untouched core forward, ON
// is serveRepositoriesLocalAs over the library mux with
// needsDB=true, so an unready reader answers the local 503,
// never the relay. Foreign credential classes keep relaying
// through the untouched d4ReadGate; the census claim covers the
// shared-key class only. The catalog row flips independently
// behind ESHU_API_CATALOG_COMPUTE. Telemetry rides serveRepositoriesLocalAs (authorizer
// observation plus the filed dispatch outcome), as on every
// sibling lane; the local graph and store spans come from the
// library's own QueryRunner and instrumented stores.

const (
	// repositoriesListPath is #257 (PG + Graph: bounded list
	// page plus selection and retirement annotation).
	repositoriesListPath = "/api/v0/repositories"
	// repositoriesFreshnessPath is #264 (PG freshness
	// composite plus graph selector and repository ref).
	repositoriesFreshnessPath = "/api/v0/repositories/{repo_id}/freshness"
)

// serveRepositoriesListRouted is the #257 flag switch.
func (s *Server) serveRepositoriesListRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesListLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesListLocal terminates one shared-key list GET
// locally with zero core contact, behind the dbReady gate (its
// selection and retirement annotation legs read the repositories
// reader).
func (s *Server) serveRepositoriesListLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

// serveRepositoriesFreshnessRouted is the #264 flag switch.
func (s *Server) serveRepositoriesFreshnessRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesFreshnessLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesFreshnessLocal terminates one shared-key
// freshness GET locally with zero core contact, behind the
// dbReady gate (its composite freshness read rides the
// repositories reader; readiness still requires the graph too,
// since selector resolution and the repository ref are graph
// legs).
func (s *Server) serveRepositoriesFreshnessLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}
