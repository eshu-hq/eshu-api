// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Repositories L2 graph leg (epic #69, repositories wave,
// census docs/decisions/repositories-census.md L2): the
// branches flip. The route is graph-AND-PG-legged behind the
// same flag and picker as the L0 vehicle
// (api/repositories_compute.go), so the census can certify the
// ON closure core-free. Pinned handler source
// (internal/query/repository/branches.go at the census pin)
// consumes both stores: resolveRepositoryPathSelector resolves
// through selector.ResolveExactForAccess over h.Neo4j AND
// h.Content (content MatchRepositories first, graph Run +
// RunSingle fallback), repositoryStatsRepositoryRef reads the
// graph base row first (Neo4j RunSingle) with a content
// ResolveRepository fallback, and the refs themselves come
// from readmodel.Refs over h.Content (ListRepositoryRefs),
// with the commit-fallback leg reading ListRepoFiles plus
// RepositoryCoverage. Readiness therefore splits
// needsDB=true: an unready graph OR an unready reader answers
// the local 503, never the relay. The catalog row flips
// independently behind ESHU_API_CATALOG_COMPUTE. Telemetry rides serveRepositoriesLocalAs as on
// every sibling lane; the local graph and store spans come
// from the library's own QueryRunner and instrumented stores.

const (
	// repositoriesBranchesPath is #260 (Graph + PG content:
	// ingestion-captured branches+tags; commit-fallback leg;
	// 400 on cross-repo cursor).
	repositoriesBranchesPath = "/api/v0/repositories/{repo_id}/branches"
)

// serveRepositoriesBranchesRouted is the #260 flag switch.
func (s *Server) serveRepositoriesBranchesRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesBranchesLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesBranchesLocal terminates one shared-key
// branches GET locally with zero core contact, behind the
// dbReady gate (its selector, ref, refs, and fallback legs
// all read the repositories reader; readiness still requires
// the graph too, since selector resolution and the repository
// ref are graph legs first).
func (s *Server) serveRepositoriesBranchesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}
