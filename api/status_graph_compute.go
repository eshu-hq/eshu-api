// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// Status PR5 graph leaves (epic #69): #287
// GET /api/v0/status/hosted-readiness (W8a wave) and #288
// GET /api/v0/status/index + GET /api/v0/index-status (D6 wave)
// flip onto the PR0 status seam (api/status_compute.go) behind
// the same ESHU_API_STATUS_COMPUTE flag. Their terminals are
// picked per wave entry by w8aWaveTerminal / d6WaveTerminal,
// behind the untouched wave gates. The census is
// docs/decisions/status-read-census.md (PR5 section).
//
// Both leaves are mixed-store reads: a PostgreSQL snapshot leg
// (plus, on index, the retirement tombstone aggregate the mux
// auto-builds from the same pool) and a Neo4j graph leg served
// by the reviewed status adapter (internal/graphread: seven
// byte-exact statements) wired as the ONE mux's Graph by
// cmd/eshu-api/status_graph_boot.go. So every wrapper below
// wires needsStore AND needsGraph true: flag ON with no probed
// reader pool or no probed graph answers the lane's local 503
// in serveStatusLocalAsAuthNeeds before the library is touched
// — never the library's graph-less degraded 200s (index
// answering repository_count 0, hosted-readiness answering
// not_ready over an unread graph), never its DB-nil 500, and
// never a relay — while the graph-free leaves on the same mux
// keep serving. Flag OFF keeps each lane's core forward byte
// for byte. Foreign credential classes still reach core
// through the wave gates; the claim covers the shared-key
// class only, as on every sibling. The hosted leaf is judged
// by the W8a authorizer pair and the index leaf by the D6
// pair, each lane naming its own.

// PR5 graph route paths the two waves carry.
const (
	statusHostedReadinessPath = "/api/v0/status/hosted-readiness"
	statusIndexPath           = "/api/v0/status/index"
	statusIndexStatusPath     = "/api/v0/index-status"
)

// serveStatusHostedReadinessRouted is the flag switch for the
// hosted-readiness spelling: OFF serves the W8a core forward
// untouched; ON serves the local lane. The two branches stay
// textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveStatusHostedReadinessRouted(w http.ResponseWriter, r *http.Request) {
	if s.statusCompute {
		s.serveStatusHostedReadinessLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

// serveStatusHostedReadinessLocal terminates one shared-key
// hosted-readiness GET locally with zero core contact.
func (s *Server) serveStatusHostedReadinessLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusHostedReadinessLocalAs(w, r, true)
}

// serveStatusHostedReadinessLocalAs is the hosted-readiness
// lane's testable core: the shared local serve behind the
// store-ready and graph-ready gates, judged by the W8a
// authorizer pair.
func (s *Server) serveStatusHostedReadinessLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAsGraph(w, r, allScopes, true, true, authorizeW8aSharedKey, w8aFamilyDenyMessage)
}

// serveStatusIndexRouted is the flag switch for the two index
// spellings: OFF serves the D6 core forward untouched; ON
// serves the local lane. The two branches stay textually
// separate so the census can certify the ON lane core-free
// while the OFF lane keeps its documented forward.
func (s *Server) serveStatusIndexRouted(w http.ResponseWriter, r *http.Request) {
	if s.statusCompute {
		s.serveStatusIndexLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveStatusIndexLocal terminates one shared-key index GET
// locally with zero core contact.
func (s *Server) serveStatusIndexLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusIndexLocalAs(w, r, true)
}

// serveStatusIndexLocalAs is the index lane's testable core:
// the shared local serve behind the store-ready and
// graph-ready gates, judged by the D6 authorizer pair.
func (s *Server) serveStatusIndexLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAsGraph(w, r, allScopes, true, true, authorizeD6SharedKey, d6FamilyDenyMessage)
}
