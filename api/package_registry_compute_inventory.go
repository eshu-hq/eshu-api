// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Package-registry #253 packages/inventory flip (epic #69, census
// docs/decisions/package-registry-census.md, #253 section), the
// sibling of the #252 count pilot (api/package_registry_compute_count.go).
// The pinned handler (internal/query/package/registry/aggregates_handler.go)
// reads only Aggregates.PackageRegistryPackageInventory, one grouped
// read over the (:Package) graph chosen by the closed group_by enum
// with a SKIP/LIMIT page window: no content, correlation, or
// collector-readiness store, so the route is graph-only and
// needsDB=false. It is served through servePackageRegistryLocalAs
// behind the same flag and picker as the vehicle
// (api/package_registry_compute.go): OFF is the untouched core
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

// packageRegistryPackagesInventoryPath is #253 (Graph only: one
// grouped, paged bucket read over (:Package)).
const packageRegistryPackagesInventoryPath = "/api/v0/package-registry/packages/inventory"

// servePackageRegistryPackagesInventoryRouted is the #253 flag switch.
func (s *Server) servePackageRegistryPackagesInventoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.packageRegistry.compute {
		s.servePackageRegistryPackagesInventoryLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// servePackageRegistryPackagesInventoryLocal terminates one shared-key
// inventory GET locally with zero core contact. needsDB is false: the
// inventory reads only the graph aggregates, so readiness requires the
// graph source and never the reader pool.
func (s *Server) servePackageRegistryPackagesInventoryLocal(w http.ResponseWriter, r *http.Request) {
	s.servePackageRegistryLocalAs(w, r, true, false)
}
