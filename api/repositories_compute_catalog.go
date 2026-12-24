// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Catalog local compute (epic #69, issue #198): local compute for
// GET /api/v0/catalog through the shared repositories coreserve library
// mux (cmd/eshu-api/repositories_boot.go) over the shared graphread
// QueryRunner and the probed internal/repositoriesread Postgres pool.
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
// before the library is touched.

// repositoriesCatalogPath is the D4 wave path for issue #198.
const repositoriesCatalogPath = "/api/v0/catalog"

// serveRepositoriesCatalogLocal terminates one shared-key catalog GET
// locally with zero core contact. Both graphReady and dbReady are
// required (needsDB=true) so a nil-DB mux can never silently omit
// workload identities or drop correlation enrichment.
func (s *Server) serveRepositoriesCatalogLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLaneLocalAs(w, r, true, true, "catalog")
}
