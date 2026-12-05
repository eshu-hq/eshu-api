// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Repositories L5 mixed leg (epic #69, repositories wave,
// census docs/decisions/repositories-census.md L5): the
// context flip (#262). The route is mixed-store behind the
// same flag and picker as the L0 vehicle
// (api/repositories_compute.go), so the census can certify
// the ON closure core-free.
//
// Pinned handler source (internal/query/repository at the
// v0.8.0 pin, re-derived from the CURRENT pin source for
// this leaf):
//
//   - selector resolves through
//     resolveRepositoryPathSelector over h.Neo4j AND
//     h.Content (content MatchRepositories first, graph Run
//     + RunSingle fallback — with the proven refinement that
//     a canonical repo-* selector short-circuits with zero
//     store calls).
//   - identity reads the repository base row first
//     (Neo4j.RunSingle over repositoryBaseCypher): a graph
//     error fails to the fixed 500, a no-row answer to the
//     404 — never a content fallback.
//   - content coverage reads the ONE-statement narrow port
//     (RepositoryContextCoverage: grouped language buckets,
//     file count derived) — not the four-statement aggregate
//     the coverage/stats legs use. A failed read degrades to
//     the repository_context_content_coverage_degraded reason
//     (a client cancel answers 499 instead of a partial).
//   - summary counts read the content read model first and
//     the three bounded graph counts (workload, platform,
//     dependency) on a cold read model; a graph-count error
//     fails the whole 200 to its fixed 500.
//   - entry points prefer the content read model
//     (RepositoryEntryPoints over content_entities) with the
//     graph fn-name fallback; infrastructure prefers the
//     content read model (ListRepoEntitiesByTypes over the
//     canonical infra types, 5000 window) with the graph
//     fallback; each degrades with its named reason.
//   - relationships, relationship overview, and consumers
//     prefer the content read model with the graph
//     traversals on a cold read model; the deployable-unit
//     merge runs only on a live read model.
//   - API surface reads the graph endpoint count (with the
//     paged detail only past zero); source-tool breakdown,
//     runtime declarations (two graph reads), and manifest
//     dependencies (delta-overlay snapshot over fact_records)
//     each degrade with their named reason instead of
//     rendering an authoritative empty.
//   - the file window reads ListRepoFiles with a 5001-row
//     lookahead and truncates at exactly 5000, disclosing
//     repository_context_file_read_truncated_at_5000; a
//     failed window degrades and skips the deployment
//     artifact load, which degrades with its own reason.
//   - deployment evidence reads the content read model
//     first — a read-model error fails to the fixed 500,
//     never the graph — then the two bounded graph
//     directions.
//   - NO CICDRunCorrelations call exists on this path: the
//     run-correlation store is story-only (handler.go wires
//     it; only the story handler reads it). Verified
//     against the v0.8.0 pin, matching the L0 correction.
//
// Readiness therefore splits needsDB=true: the mux's DB is
// the probed repositories reader pool, so an unready graph
// OR an unready reader answers the local 503, never the
// relay. No boot change: the L0 graph wiring and the reader
// pool already feed buildRepositoriesMuxForFlag
// (cmd/eshu-api/repositories_boot.go). The catalog row flips
// independently behind ESHU_API_CATALOG_COMPUTE. Telemetry rides
// serveRepositoriesLocalAs as on every sibling lane; the
// local graph and store spans come from the library's own
// QueryRunner and instrumented stores.

const (
	// repositoriesContextPath is #262 (Graph + PG content +
	// manifest: mixed-store fan-out with the per-read
	// degraded reason vocabulary).
	repositoriesContextPath = "/api/v0/repositories/{repo_id}/context"
)

// serveRepositoriesContextRouted is the #262 flag switch.
func (s *Server) serveRepositoriesContextRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesContextLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesContextLocal terminates one shared-key
// context GET locally with zero core contact, behind the
// dbReady gate (its selector, coverage, read-model, file
// window, hydration, and manifest legs read the repositories
// reader; readiness still requires the graph too, since the
// identity and every auxiliary panel are graph legs first).
func (s *Server) serveRepositoriesContextLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}
