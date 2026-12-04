// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Package-registry #249 dependencies list flip (epic #69, census
// docs/decisions/package-registry-census.md, #249 section): the third
// flipped route of the family and the second Graph + PG leaf. The
// pinned handler (internal/query/package/registry/dependencies_handler.go
// listDependencies) reads the package-native dependency rows over the
// (:PackageDependency)-[:DEPENDS_ON_PACKAGE]->(:Package) graph through
// Neo4j.Run, selected by package_id or version_id with a
// (version_id, uid) cursor, and attaches the collector readiness
// envelope through CollectorReadiness. That is a collector_instances
// read over the reader pool, run on an EMPTY page only: a non-empty
// page is classified ready_with_results without consulting the probe
// (collector_readiness.go collectorListReadiness). So the route is
// graph + PG and needsDB=true: readiness requires the graph source AND
// the probed reader pool.
//
// The db-ready gate is load-bearing for parity, not hygiene, exactly as
// for packages (#251): a library built without the pool still mounts
// this route, and on an empty page its readiness store fails
// ("collector list readiness database is required") into a 200
// readiness_unavailable body where core, with a pool, answers the real
// verdict. Gating on dbReady makes an unready pool the local 503
// instead of that silent shape difference.
//
// The route is served through servePackageRegistryLocalAs behind the
// same flag and picker as the vehicle
// (api/package_registry_compute.go): OFF is the untouched core
// forward, ON answers the shared-key class from the library mux when
// both stores are ready, and an unready store or absent library
// answers the local 503, never the relay. Foreign credential classes
// keep relaying through the untouched d4ReadGate. The shared key is the
// all-scopes caller, so the handler's scoped gate
// (packageRegistryDependenciesGate: empty-grant short-circuit and the
// version_id-to-package anchor resolution) is never entered past its
// all-scopes pass-through. The trailing-slash twin and the v1 alias
// ride the same gated terminal (the wave registers pattern+"/" for
// this row; it is not a d4SlashSkip entry). Telemetry rides
// servePackageRegistryLocalAs (authorizer observation plus the filed
// dispatch outcome); the library's own
// query.package_registry_dependencies span and the local graph store
// span are the local evidence.
//
// Boot posture (cmd/eshu-api/package_registry_boot.go) is unchanged:
// the library mux is built only when both the graph and the probed
// reader pool are present.

// packageRegistryDependenciesPath is #249 (Graph + PG: the dependency
// rows from the graph, the collector readiness probe from
// collector_instances on an empty page).
const packageRegistryDependenciesPath = "/api/v0/package-registry/dependencies"

// servePackageRegistryDependenciesRouted is the #249 flag switch.
func (s *Server) servePackageRegistryDependenciesRouted(w http.ResponseWriter, r *http.Request) {
	if s.packageRegistry.compute {
		s.servePackageRegistryDependenciesLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// servePackageRegistryDependenciesLocal terminates one shared-key
// dependencies list GET locally with zero core contact. needsDB is
// true: the empty page reads collector_instances, so readiness
// requires the graph source and the reader pool.
func (s *Server) servePackageRegistryDependenciesLocal(w http.ResponseWriter, r *http.Request) {
	s.servePackageRegistryLocalAs(w, r, true, true)
}
