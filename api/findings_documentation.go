// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
)

// Documentation routes on the findings lane (eshu-hq/eshu-api#213–
// #218; census docs/decisions/documentation-census.md). The six
// PostgreSQL-only GETs flip behind ESHU_API_DOCUMENTATION_COMPUTE; they
// keep their D4 wave entries (api/d4_wave.go), their routes()
// registration, and the untouched d4ReadGate. serveD4Terminated
// (api/d4_terminate.go), the D4 forward every documentation entry
// already reaches, hands them here by their mux-registered pattern
// through documentationPatternTerminal. No route has a graph leg.
//
// The registration a pattern names also decides the spellings it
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

// documentationPatternTerminal maps a mux-registered pattern to its
// documentation flag switch: "GET " plus a flipped wave path, or the
// slash twin routes() registers beside it. Any other pattern,
// including the empty one of a request no mux matched, yields nil.
func (s *Server) documentationPatternTerminal(pattern string) http.HandlerFunc {
	path, ok := strings.CutPrefix(pattern, http.MethodGet+" ")
	if !ok {
		return nil
	}
	if trimmed, twin := strings.CutSuffix(path, "/"); twin {
		path = trimmed
	}
	return s.documentationTerminal(path)
}

// documentationTerminal is the documentation family's findings
// selector: one case per flipped route, nil for every other path.
func (s *Server) documentationTerminal(path string) http.HandlerFunc {
	switch path {
	case documentationPacketFreshnessPath:
		return s.serveDocumentationPacketFreshnessRouted
	case documentationFactsPath:
		return s.serveDocumentationFactsRouted
	case documentationFindingsPath:
		return s.serveDocumentationFindingsRouted
	case documentationFindingsCountPath:
		return s.serveDocumentationFindingsCountRouted
	case documentationFindingsInventoryPath:
		return s.serveDocumentationFindingsInventoryRouted
	case documentationFindingPacketPath:
		return s.serveDocumentationFindingPacketRouted
	default:
		return nil
	}
}

// The routed terminals are the flag switches: OFF serves the D4 core
// forward untouched (serveD4TerminatedAs, never serveD4Terminated,
// which would hand the call straight back here); ON serves the local
// lane. The two branches stay textually separate so the census can
// certify the ON lane core-free.

func (s *Server) serveDocumentationPacketFreshnessRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.Documentation {
		s.serveDocumentationPacketFreshnessLocal(w, r)
		return
	}
	s.serveD4TerminatedAs(w, r, true)
}

func (s *Server) serveDocumentationFactsRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.Documentation {
		s.serveDocumentationFactsLocal(w, r)
		return
	}
	s.serveD4TerminatedAs(w, r, true)
}

func (s *Server) serveDocumentationFindingsRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.Documentation {
		s.serveDocumentationFindingsLocal(w, r)
		return
	}
	s.serveD4TerminatedAs(w, r, true)
}

func (s *Server) serveDocumentationFindingsCountRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.Documentation {
		s.serveDocumentationFindingsCountLocal(w, r)
		return
	}
	s.serveD4TerminatedAs(w, r, true)
}

func (s *Server) serveDocumentationFindingsInventoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.Documentation {
		s.serveDocumentationFindingsInventoryLocal(w, r)
		return
	}
	s.serveD4TerminatedAs(w, r, true)
}

func (s *Server) serveDocumentationFindingPacketRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.Documentation {
		s.serveDocumentationFindingPacketLocal(w, r)
		return
	}
	s.serveD4TerminatedAs(w, r, true)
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
