// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Package-registry #252 packages/count flip (epic #69, census
// docs/decisions/package-registry-census.md, #252 section): the first
// flipped route of the family, the pilot leaf. The pinned handler
// (internal/query/package/registry/aggregates_handler.go) reads only
// Aggregates.CountPackageRegistryPackages over the (:Package) graph:
// no content, correlation, or collector-readiness store, so the route
// is graph-only and needsDB=false. It is served through
// servePackageRegistryLocalAs behind the same flag and picker as the
// vehicle (api/package_registry_compute.go): OFF is the untouched core
// forward, ON answers the shared-key class from the library mux when
// the graph source opened, and an unready graph or absent library
// answers the local 503, never the relay. Foreign credential classes
// keep relaying through the untouched d4ReadGate; the census claim
// covers the shared-key class only. The trailing-slash twin and the v1
// alias ride the same gated terminal (the wave registers pattern+"/"
// for this row; it is not a d4SlashSkip entry). Telemetry rides
// servePackageRegistryLocalAs (authorizer observation plus the filed
// dispatch outcome); the local graph store span and the library's
// query.package_registry_aggregate span come from the library itself.
//
// Boot posture (cmd/eshu-api/package_registry_boot.go) is unchanged:
// the library mux is built only when both the graph and the probed
// reader pool are present, so with the pool absent this route still
// answers the local 503 until a later change relaxes the boot.

// packageRegistryPackagesCountPath is #252 (Graph only: filtered
// (:Package) total plus the per-ecosystem rollup).
const packageRegistryPackagesCountPath = "/api/v0/package-registry/packages/count"

// servePackageRegistryPackagesCountRouted is the #252 flag switch.
func (s *Server) servePackageRegistryPackagesCountRouted(w http.ResponseWriter, r *http.Request) {
	if s.packageRegistry.compute {
		s.servePackageRegistryPackagesCountLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// servePackageRegistryPackagesCountLocal terminates one shared-key
// count GET locally with zero core contact. needsDB is false: the
// count reads only the graph aggregates, so readiness requires the
// graph source and never the reader pool.
func (s *Server) servePackageRegistryPackagesCountLocal(w http.ResponseWriter, r *http.Request) {
	s.servePackageRegistryLocalAs(w, r, true, false)
}
