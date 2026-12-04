// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Package-registry #251 packages list flip (epic #69, census
// docs/decisions/package-registry-census.md, #251 section): the first
// Graph + PG leaf of the family. The pinned handler
// (internal/query/package/registry/handler.go listPackages) reads
// package rows and version counts over the (:Package) and
// (:PackageVersion) graph through Neo4j.Run, and on an EMPTY page
// attaches the collector readiness envelope through
// CollectorReadiness, a collector_instances read over the reader
// pool. So the route is graph + PG and needsDB=true: readiness
// requires the graph source AND the probed reader pool.
//
// The db-ready gate is load-bearing for parity, not hygiene: a
// library built without the pool still mounts this route, and on an
// empty page its readiness store fails ("collector list readiness
// database is required") into a 200 readiness_unavailable body where
// core, with a pool, answers the real verdict. Gating on dbReady
// makes an unready pool the local 503 instead of that silent shape
// difference. The route is served through servePackageRegistryLocalAs
// behind the same flag and picker as the vehicle
// (api/package_registry_compute.go): OFF is the untouched core
// forward, ON answers the shared-key class from the library mux when
// both stores are ready, and an unready store or absent library
// answers the local 503, never the relay. Foreign credential classes
// keep relaying through the untouched d4ReadGate; the census claim
// covers the shared-key class only. The shared key is the all-scopes
// caller, so the handler's scoped gates (correlation grants, name
// anchor candidates) are never entered. The trailing-slash twin and
// the v1 alias ride the same gated terminal (the wave registers
// pattern+"/" for this row; it is not a d4SlashSkip entry).
// Telemetry rides servePackageRegistryLocalAs (authorizer observation
// plus the filed dispatch outcome); the library's own
// query.package_registry_packages span and the local graph store span
// are the local evidence.
//
// Boot posture (cmd/eshu-api/package_registry_boot.go) is unchanged:
// the library mux is built only when both the graph and the probed
// reader pool are present.

// packageRegistryPackagesPath is #251 (Graph + PG: the package rows
// and version counts from the graph, the collector readiness probe
// from collector_instances on an empty page).
const packageRegistryPackagesPath = "/api/v0/package-registry/packages"

// servePackageRegistryPackagesRouted is the #251 flag switch.
func (s *Server) servePackageRegistryPackagesRouted(w http.ResponseWriter, r *http.Request) {
	if s.packageRegistry.compute {
		s.servePackageRegistryPackagesLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// servePackageRegistryPackagesLocal terminates one shared-key packages
// list GET locally with zero core contact. needsDB is true: the empty
// page reads collector_instances, so readiness requires the graph
// source and the reader pool.
func (s *Server) servePackageRegistryPackagesLocal(w http.ResponseWriter, r *http.Request) {
	s.servePackageRegistryLocalAs(w, r, true, true)
}
