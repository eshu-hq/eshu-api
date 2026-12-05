// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Repositories L4 content-B leg (epic #69, repositories wave,
// census docs/decisions/repositories-census.md L4): content
// (#261), coverage (#263), and stats (#265). All three are
// content-store reads behind the same flag and picker as the
// L0 vehicle (api/repositories_compute.go), so the census can
// certify the ON closure core-free.
//
// Pinned handler source (internal/query/repository at the
// census pin):
//
//   - content resolves through selector.ResolveExactForAccess
//     over h.Neo4j AND h.Content (content MatchRepositories
//     first, graph Run + RunSingle fallback — with the proven
//     refinement that a canonical repo-* selector
//     short-circuits with zero store calls), re-reads the
//     repository ref through repositoryStatsRepositoryRef
//     (graph RunSingle base row first, content
//     ResolveRepository fallback), then reads the single file
//     through GetFileContent and validates the requested ref
//     through readmodel.ValidateSelectedRepositoryRef (404
//     unknown, 409 stale or ref-less). Bytes are the indexed
//     bytes: UTF-8 as utf-8, non-UTF-8 base64-encoded, capped
//     at 1 MiB with truncated=true (cut back to the rune
//     boundary).
//   - coverage resolves the selector the same way, re-resolves
//     through resolveCoverageRepositoryID, then reads the
//     content store FIRST: when RepositoryCoverage is
//     available the graph legs never run (the response carries
//     "graph coverage stats skipped because content store
//     coverage is available"). Only when the content store is
//     ABSENT (nil Content, which the seam 503s before the lane
//     is reached) does the local leg fall back to the 2
//     s-bounded graph coverage stats — a fallback, never a
//     dual serve. A failed content read answers the fixed 500
//     ("repository coverage query failed") with zero graph
//     statements, never the fallback; a failed graph read
//     answers its error status instead of a partial.
//   - stats resolves through resolveRepositoryStatsPathSelector
//     (bounded graph-read 503/504 contract on the selector),
//     reads the repository identity through
//     repositoryStatsRepositoryRef (graph base row first,
//     content fallback only when the graph returns no row — a
//     graph error fails, never falls back), then reads the
//     content coverage under the 2 s route timeout. A failed
//     coverage read degrades to the 200 partial (null counts,
//     missing_evidence, closed last_error set) or answers
//     503/499 through the fence/cancel mapping — never the
//     whole-graph traversal the coverage leg keeps.
//
// Readiness therefore splits needsDB=true on all three: the
// mux's DB is the probed repositories reader pool, so an
// unready graph OR an unready reader answers the local 503,
// never the relay. No boot change: the L0 graph wiring and
// the reader pool already feed buildRepositoriesMuxForFlag
// (cmd/eshu-api/repositories_boot.go). The catalog row flips
// independently behind ESHU_API_CATALOG_COMPUTE. Telemetry rides
// serveRepositoriesLocalAs as on every sibling lane; the
// local graph and store spans come from the library's own
// QueryRunner and instrumented stores.

const (
	// repositoriesContentPath is #261 (PG content: single
	// indexed file bytes; UTF-8 with base64+truncation
	// envelope; 409 on unindexed ref).
	repositoriesContentPath = "/api/v0/repositories/{repo_id}/content"
	// repositoriesCoveragePath is #263 (PG content coverage
	// primary, 2 s-bounded graph fallback; closed last_error
	// strings).
	repositoriesCoveragePath = "/api/v0/repositories/{repo_id}/coverage"
	// repositoriesStatsPath is #265 (graph + PG content:
	// bounded identity plus content coverage under the 2 s
	// route timeout; null counts + missing_evidence, never
	// whole-graph fallback).
	repositoriesStatsPath = "/api/v0/repositories/{repo_id}/stats"
)

// serveRepositoriesContentRouted is the #261 flag switch.
func (s *Server) serveRepositoriesContentRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesContentLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesContentLocal terminates one shared-key
// content GET locally with zero core contact, behind the
// dbReady gate (its selector, ref, ref-validation, and file
// legs all read the repositories reader; readiness still
// requires the graph too, since selector resolution and the
// repository ref are graph legs first).
func (s *Server) serveRepositoriesContentLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

// serveRepositoriesCoverageRouted is the #263 flag switch.
func (s *Server) serveRepositoriesCoverageRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesCoverageLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesCoverageLocal terminates one shared-key
// coverage GET locally with zero core contact, behind the
// dbReady gate (its selector and content-coverage legs read
// the repositories reader; readiness still requires the graph
// too, since selector resolution runs the graph leg and the
// content-unavailable fallback reads graph stats).
func (s *Server) serveRepositoriesCoverageLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

// serveRepositoriesStatsRouted is the #265 flag switch.
func (s *Server) serveRepositoriesStatsRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesStatsLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesStatsLocal terminates one shared-key stats
// GET locally with zero core contact, behind the dbReady gate
// (its selector, identity, and content-coverage legs read the
// repositories reader; readiness still requires the graph
// too, since selector resolution and the repository identity
// are graph legs first).
func (s *Server) serveRepositoriesStatsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}
