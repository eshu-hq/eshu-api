// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Package-registry #250 dependency-chains flip (epic #69, census
// docs/decisions/package-registry-census.md, #250 section): the last
// leaf of the family. The pinned handler
// (internal/query/package/registry/dependency_chains_handler.go
// listDependencyChains) runs:
//
//   - the repository selector, selector.ResolveForRequestWithAccess
//     over Neo4j and Content, the same call as #248: a canonical id
//     reads nothing; any other repository_id value reads the Content
//     catalog (ingestion_scopes scope_id, scope_kind, payload) and
//     falls back to the graph (:Repository) lookup only when the
//     catalog matched nothing;
//   - ResolvePackageDependencyChains (dependency_chains.go), two reads
//     of the correlation store over fact_records, ingestion_scopes, and
//     scope_generations: the consumption page anchored on the resolved
//     repository (keyset cursor after_correlation_id), then one batched
//     publication/ownership read over the distinct consumed package
//     ids, skipped when the page is empty.
//
// There is no collector readiness probe on this route, empty page
// included, so collector_instances is never read. The grant manifest
// already covers every column these legs read
// (internal/packageregistryread/grants.go).
//
// So the route is graph + PG and needsDB=true. A library built without
// the pool has a nil Content store and a correlation store that fails,
// both answer shapes core never ships; gating on dbReady makes an
// unready pool the local 503 instead. The route rides
// servePackageRegistryLocalAs behind the same flag and picker as its
// siblings: OFF is the untouched core forward, ON answers the
// shared-key class from the library mux when both stores are ready,
// and an unready store or absent library answers the local 503, never
// the relay. The shared key is the all-scopes caller, so the selector
// and both correlation reads run unscoped. The trailing-slash twin and
// the v1 alias ride the same gated terminal. Telemetry rides
// servePackageRegistryLocalAs; the library's own
// query.package_registry_dependency_chains span is the local evidence.

// packageRegistryDependencyChainsPath is #250 (Graph + PG + Content:
// the selector catalog and graph reads and the two correlation reads).
const packageRegistryDependencyChainsPath = "/api/v0/package-registry/dependency-chains"

// servePackageRegistryDependencyChainsRouted is the #250 flag switch.
func (s *Server) servePackageRegistryDependencyChainsRouted(w http.ResponseWriter, r *http.Request) {
	if s.packageRegistry.compute {
		s.servePackageRegistryDependencyChainsLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// servePackageRegistryDependencyChainsLocal terminates one shared-key
// dependency-chains GET locally with zero core contact. needsDB is
// true: the catalog and both correlation reads use the reader pool.
func (s *Server) servePackageRegistryDependencyChainsLocal(w http.ResponseWriter, r *http.Request) {
	s.servePackageRegistryLocalAs(w, r, true, true)
}
