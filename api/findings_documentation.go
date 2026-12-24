// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Documentation routes on the findings lane (eshu-hq/eshu-api#213–
// #218; census docs/decisions/documentation-census.md). The six
// PostgreSQL-only GETs flip behind ESHU_API_DOCUMENTATION_COMPUTE; they
// keep their D4 wave entries (api/d4_wave.go), their routes()
// registration, and the untouched d4ReadGate. The documentation case
// of d4FamilyTerminal (api/d4_family_terminal.go) hands each
// documentation entry to documentationWaveTerminal, which picks its
// flag switch through the per-route selector below. No route has a
// graph leg.
//
// routes() registers one gated handler for an entry and, except for
// the two d4SlashSkip literals (count and inventory), its slash twin,
// so the registration a request matches decides the spellings it
// serves: the findings list's slash twin carries findings/,
// findings/count/, findings/inventory/, and any unmatched path under
// findings/; the facts list's carries facts/*. The library answers
// those exactly as the core forward does today (pinned by the
// differential suites).
//
// count and inventory migrate byte-equal, including the census's
// upstream drift: their aggregate clauses carry no generation
// predicate, unlike the list route. That is core's to fix; this lane
// copies it.

// Flipped documentation wave patterns.
const (
	documentationPacketFreshnessPath   = "/api/v0/documentation/evidence-packets/{packet_id}/freshness"
	documentationFactsPath             = "/api/v0/documentation/facts"
	documentationFindingsPath          = "/api/v0/documentation/findings"
	documentationFindingsCountPath     = "/api/v0/documentation/findings/count"
	documentationFindingsInventoryPath = "/api/v0/documentation/findings/inventory"
	documentationFindingPacketPath     = "/api/v0/documentation/findings/{finding_id}/evidence-packet"
)

// documentationWaveTerminal picks the terminal for one documentation
// wave entry: its flag switch when the selector names the path, and
// the untouched core forward for any documentation row no leaf names.
func (s *Server) documentationWaveTerminal(entry d4Route) http.HandlerFunc {
	if routed := s.documentationTerminal(entry.Path); routed != nil {
		return routed
	}
	return s.serveD4Terminated
}

// documentationTerminal is the documentation family's findings
// selector: one case per flipped route, nil for every other path.
func (s *Server) documentationTerminal(path string) http.HandlerFunc {
	switch path {
	case documentationPacketFreshnessPath:
		return s.serveDocumentationPacketFreshnessLocal
	case documentationFactsPath:
		return s.serveDocumentationFactsLocal
	case documentationFindingsPath:
		return s.serveDocumentationFindingsLocal
	case documentationFindingsCountPath:
		return s.serveDocumentationFindingsCountLocal
	case documentationFindingsInventoryPath:
		return s.serveDocumentationFindingsInventoryLocal
	case documentationFindingPacketPath:
		return s.serveDocumentationFindingPacketLocal
	default:
		return nil
	}
}

// The local terminals serve one shared-key GET with zero core contact:
// PG-legged, no graph leg.

func (s *Server) serveDocumentationPacketFreshnessLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveDocumentationFactsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveDocumentationFindingsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveDocumentationFindingsCountLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveDocumentationFindingsInventoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveDocumentationFindingPacketLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}
