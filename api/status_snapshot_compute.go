// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// Status PR1 snapshot-core leaves (epic #69): #284 collectors,
// #290 ingester detail, and #293 pipeline flip onto the PR0
// status seam (api/status_compute.go) behind the same
// ESHU_API_STATUS_COMPUTE flag and the untouched D6 wave gate,
// their terminals picked per wave entry by d6WaveTerminal
// (api/supplychain_compute.go). The census is
// docs/decisions/status-read-census.md (PR1 section).
//
// All three are PostgreSQL snapshot reads with no static shape:
// a DB-nil library mux answers each with its own read-failed 500
// (executed in api/status_ingesters_parity_test.go), so every
// wrapper below wires needsStore true — flag ON with no probed
// reader pool answers the lane's local 503 in serveStatusLocalAs
// before the library is touched, never that 500 and never a
// relay, while the static ingesters list keeps serving from the
// same mux. Flag OFF keeps serveD6Terminated byte for byte on
// every spelling below. Foreign credential classes still reach
// core through d6ReadGate; the claim covers the shared-key class
// only, as on the pilot.
//
// The wrappers live here, not in api/status_compute.go, so that
// file stays the seam (flag, store gate, outcome filing) and this
// file stays the per-leaf terminal table, the split the
// supply-chain lane's LocalAs wrappers make inside one file.

// Snapshot-core route paths the D6 wave carries for PR1.
const (
	statusCollectorsPath          = "/api/v0/status/collectors"
	statusCollectorsAliasPath     = "/api/v0/collectors"
	statusIngesterDetailPath      = "/api/v0/status/ingesters/{ingester}"
	statusIngesterDetailAliasPath = "/api/v0/ingesters/{ingester}"
	statusPipelinePath            = "/api/v0/status/pipeline"
)

// serveStatusCollectorsRouted is the flag switch for the
// collectors spellings: OFF serves the core forward untouched; ON
// serves the local lane. The two branches stay textually separate
// so the census can certify the ON lane core-free while the OFF
// lane keeps its documented forward.
func (s *Server) serveStatusCollectorsRouted(w http.ResponseWriter, r *http.Request) {
	if s.statusCompute {
		s.serveStatusCollectorsLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveStatusCollectorsLocal terminates one shared-key collectors
// GET locally with zero core contact.
func (s *Server) serveStatusCollectorsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusCollectorsLocalAs(w, r, true)
}

// serveStatusCollectorsLocalAs is the collectors lane's testable
// core: the shared local serve behind the store-ready gate.
func (s *Server) serveStatusCollectorsLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, true)
}

// serveStatusIngesterDetailRouted is the flag switch for the
// ingester-detail spellings: OFF serves the core forward
// untouched; ON serves the local lane.
func (s *Server) serveStatusIngesterDetailRouted(w http.ResponseWriter, r *http.Request) {
	if s.statusCompute {
		s.serveStatusIngesterDetailLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveStatusIngesterDetailLocal terminates one shared-key
// ingester-detail GET locally with zero core contact.
func (s *Server) serveStatusIngesterDetailLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusIngesterDetailLocalAs(w, r, true)
}

// serveStatusIngesterDetailLocalAs is the detail lane's testable
// core: the shared local serve behind the store-ready gate.
func (s *Server) serveStatusIngesterDetailLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, true)
}

// serveStatusPipelineRouted is the flag switch for the pipeline
// spelling: OFF serves the core forward untouched; ON serves the
// local lane.
func (s *Server) serveStatusPipelineRouted(w http.ResponseWriter, r *http.Request) {
	if s.statusCompute {
		s.serveStatusPipelineLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveStatusPipelineLocal terminates one shared-key pipeline GET
// locally with zero core contact.
func (s *Server) serveStatusPipelineLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusPipelineLocalAs(w, r, true)
}

// serveStatusPipelineLocalAs is the pipeline lane's testable core:
// the shared local serve behind the store-ready gate.
func (s *Server) serveStatusPipelineLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, true)
}
