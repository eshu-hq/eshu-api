// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
)

// IaC routes on the findings lane (eshu-hq/eshu-api#230, #410–#414;
// census docs/decisions/iac-census.md). Five routes flip behind
// ESHU_API_IAC_COMPUTE: the resources GET (PG + graph) and the four
// management POSTs (PG only). POST /api/v0/iac/dead (#410) flips
// independently behind ESHU_API_IAC_DEAD_COMPUTE (PG only).
//
// These routes sit inside RequireAuth (api/router.go), not a wave gate:
// only the shared key reaches a terminal, so flag ON keeps the standing
// 401 for every other credential and adds no relay. The router is
// untouched: iacWriteThrough (api/iac.go) asks iacPatternTerminal with
// the pattern it matched. The slash twins ride the same terminal. With
// the reader (and, for resources, the graph) ready, the library 404s
// them as the core forward does; while not ready, the seam answers the
// local 503 before the library sees the path.

// Flipped IaC route paths.
const (
	iacResourcesPath                     = "/api/v0/iac/resources"
	iacUnmanagedResourcesPath            = "/api/v0/iac/unmanaged-resources"
	iacManagementStatusPath              = "/api/v0/iac/management-status"
	iacManagementStatusExplainPath       = "/api/v0/iac/management-status/explain"
	iacTerraformImportPlanCandidatesPath = "/api/v0/iac/terraform-import-plan/candidates"
	iacDeadPath                          = "/api/v0/iac/dead"
)

// iacTerminal is the IaC family's findings selector: one case per
// flipped route, nil for every other path.
func (s *Server) iacTerminal(path string) http.HandlerFunc {
	switch path {
	case iacResourcesPath:
		return s.serveIaCResourcesLocal
	case iacUnmanagedResourcesPath:
		return s.serveIaCUnmanagedResourcesLocal
	case iacManagementStatusPath:
		return s.serveIaCManagementStatusLocal
	case iacManagementStatusExplainPath:
		return s.serveIaCManagementStatusExplainLocal
	case iacTerraformImportPlanCandidatesPath:
		return s.serveIaCTerraformImportPlanCandidatesLocal
	case iacDeadPath:
		return s.serveIaCDeadLocal
	default:
		return nil
	}
}

// iacPatternTerminal maps the router pattern iacWriteThrough matched
// ("METHOD /path" or its slash twin "METHOD /path/") to the findings
// selector's routed terminal, or nil (the forward) when the pattern is
// not a registered IaC route or no selector claims its path. The method
// must be the registered one, so a pattern never borrows another route's
// terminal.
func (s *Server) iacPatternTerminal(pattern string) http.HandlerFunc {
	route := strings.TrimSuffix(pattern, "/")
	for _, registered := range append(append([]string(nil), iacNativeRoutes...), iacResourcesRoutes...) {
		if route == registered {
			_, path, _ := strings.Cut(registered, " ")
			return s.findingsTerminal(path)
		}
	}
	return nil
}

// The local terminals serve one shared-key call with zero core contact.
// Every route is PG-legged (a nil-DB library panics on five of them, so
// the db-ready gate is mandatory); only resources is graph-legged.

func (s *Server) serveIaCResourcesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, true)
}

func (s *Server) serveIaCUnmanagedResourcesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveIaCManagementStatusLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveIaCManagementStatusExplainLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveIaCTerraformImportPlanCandidatesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveIaCDeadLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}
