// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"os"
	"strings"
)

// Catalog local compute (epic #69, issue #198): flag-gated local
// compute for GET /api/v0/catalog behind its own independent boolean
// flag ESHU_API_CATALOG_COMPUTE (default OFF).
//
// Flag OFF (default) is byte-for-byte core forward (serveD4Terminated).
// Flag ON serves the shared-key class locally through the shared
// repositories coreserve library mux (cmd/eshu-api/repositories_boot.go)
// over the shared graphread QueryRunner and the probed
// internal/repositoriesread Postgres pool, with zero core-origin HTTP
// calls.
//
// Readiness strictly requires BOTH repositoriesGraphReady AND
// repositoriesDBReady (needsDB=true): in the pinned coreserve handler
// (internal/query/repository/catalog.go), a nil Graph falls back to a
// content-only listing with a limitation, a nil Content store silently
// omits workload identities (ListWorkloadIdentities), and a nil or
// failing ServiceCatalogCorrelations store silently drops tier,
// category, and domain enrichment. Requiring needsDB=true guarantees
// a nil-DB mux can never answer 200 with omitted identities or
// swallowed enrichment; missing either store answers the local 503
// before the library is touched, never the relay.
//
// All ten /api/v0/repositories/* routes remain switched strictly on
// s.repositoriesCompute, and GET /api/v0/catalog switches strictly on
// s.catalogCompute: either flag may be toggled independently without
// affecting the other's routing.

// CatalogComputeEnvVar is the catalog local compute flag. Read once at
// boot by cmd/eshu-api alongside RepositoriesComputeEnvVar; unset or
// any other value keeps GET /api/v0/catalog on its core forward. "1"
// or "true" (trimmed, case-insensitive) switches the shared-key class
// to local computation.
const CatalogComputeEnvVar = "ESHU_API_CATALOG_COMPUTE"

// repositoriesCatalogPath is the D4 wave path for issue #198.
const repositoriesCatalogPath = "/api/v0/catalog"

// CatalogComputeEnabled reports whether the catalog compute flag is
// switched on for this process. Default off: today's core forward.
func CatalogComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(CatalogComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithCatalogCompute switches the catalog compute flag on this server
// and returns the server for chaining. Default (zero value) is off:
// byte-identical core forward.
func (s *Server) WithCatalogCompute(on bool) *Server {
	s.catalogCompute = on
	return s
}

// serveRepositoriesCatalogRouted is the #198 flag switch. It inspects
// only s.catalogCompute (never s.repositoriesCompute).
func (s *Server) serveRepositoriesCatalogRouted(w http.ResponseWriter, r *http.Request) {
	if s.catalogCompute {
		s.serveRepositoriesCatalogLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesCatalogLocal terminates one shared-key catalog GET
// locally with zero core contact. Both graphReady and dbReady are
// required (needsDB=true) so a nil-DB mux can never silently omit
// workload identities or drop correlation enrichment.
func (s *Server) serveRepositoriesCatalogLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLaneLocalAs(w, r, true, true, "catalog")
}
