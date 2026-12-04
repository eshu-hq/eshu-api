// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Package-registry #248 correlations flip (epic #69, census
// docs/decisions/package-registry-census.md, #248 section): the first
// leaf of the family whose handler resolves a repository selector. The
// pinned handler (internal/query/package/registry/correlation_handler.go
// listCorrelations) runs three legs:
//
//   - the repository selector, selector.ResolveForRequestWithAccess
//     over Neo4j and Content: a canonical id (repo://, repo-,
//     repository:) reads nothing; any other repository_id value reads
//     the Content catalog (MatchRepositories over ingestion_scopes
//     scope_id, scope_kind, payload) and falls back to the graph
//     (:Repository) lookup only when the catalog matched nothing;
//   - the correlation store over fact_records, ingestion_scopes, and
//     scope_generations;
//   - on an EMPTY page only, the collector readiness probe over
//     collector_instances.
//
// So the route is graph + PG and needsDB=true. The db-ready gate is
// load-bearing for parity: a library built without the pool has a nil
// Content store (the catalog leg silently skips to the graph) and a
// correlation store that fails, both answer shapes core never ships.
// Gating on dbReady makes an unready pool the local 503 instead. The
// route rides servePackageRegistryLocalAs behind the same flag and
// picker as its siblings: OFF is the untouched core forward, ON answers
// the shared-key class from the library mux when both stores are
// ready, and an unready store or absent library answers the local 503,
// never the relay. The shared key is the all-scopes caller, so the
// selector and the correlation read run unscoped (no allow-list
// arrays) and the scoped gates are never entered. The trailing-slash
// twin and the v1 alias ride the same gated terminal. Telemetry rides
// servePackageRegistryLocalAs; the library's own
// query.package_registry_correlations span is the local evidence.
//
// Boot posture (cmd/eshu-api/package_registry_boot.go) is unchanged:
// the library mux is built only when both the graph and the probed
// reader pool are present, and the pool's grant census now names the
// catalog columns (internal/packageregistryread/grants.go).

// packageRegistryCorrelationsPath is #248 (Graph + PG + Content: the
// selector catalog and graph reads, the correlation facts, and the
// collector readiness probe on an empty page).
const packageRegistryCorrelationsPath = "/api/v0/package-registry/correlations"

// servePackageRegistryCorrelationsRouted is the #248 flag switch.
func (s *Server) servePackageRegistryCorrelationsRouted(w http.ResponseWriter, r *http.Request) {
	if s.packageRegistry.compute {
		s.servePackageRegistryCorrelationsLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// servePackageRegistryCorrelationsLocal terminates one shared-key
// correlations GET locally with zero core contact. needsDB is true:
// the catalog, the correlation facts, and the empty-page probe all
// read the reader pool.
func (s *Server) servePackageRegistryCorrelationsLocal(w http.ResponseWriter, r *http.Request) {
	s.servePackageRegistryLocalAs(w, r, true, true)
}
