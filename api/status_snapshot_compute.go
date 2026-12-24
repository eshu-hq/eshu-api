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
// docs/decisions/status-read-census.md (PR1 section). PR2 adds
// the projection leaves on the same terms: #283
// collector-readiness (both spellings; the handler's 30 s
// readiness cache lives inside the library mux instance, so
// nothing dest-side caches), #285 freshness-causality, and #294
// semantic-extraction (its handler's nil-reader zero-shape 200
// is dead under the mux — a DB-nil mux 500s it — so it wires
// needsStore true like every other leaf here; census PR2
// section).
//
// All six are PostgreSQL snapshot reads with no static shape:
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

// Projection route paths the D6 wave carries for PR2.
const (
	statusCollectorReadinessPath      = "/api/v0/status/collector-readiness"
	statusCollectorReadinessAliasPath = "/api/v0/collector-readiness"
	statusFreshnessCausalityPath      = "/api/v0/status/freshness-causality"
	statusSemanticExtractionPath      = "/api/v0/status/semantic-extraction"
)

// Operations route paths the D6 wave carries for PR3.
const (
	statusOperationsPath           = "/api/v0/status/operations"
	statusOperatorControlPlanePath = "/api/v0/status/operator-control-plane"
)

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

// serveStatusCollectorReadinessLocal terminates one shared-key
// collector-readiness GET locally with zero core contact.
func (s *Server) serveStatusCollectorReadinessLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusCollectorReadinessLocalAs(w, r, true)
}

// serveStatusCollectorReadinessLocalAs is the readiness lane's
// testable core: the shared local serve behind the store-ready
// gate.
func (s *Server) serveStatusCollectorReadinessLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, true)
}

// serveStatusFreshnessCausalityLocal terminates one shared-key
// freshness-causality GET locally with zero core contact.
func (s *Server) serveStatusFreshnessCausalityLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusFreshnessCausalityLocalAs(w, r, true)
}

// serveStatusFreshnessCausalityLocalAs is the causality lane's
// testable core: the shared local serve behind the store-ready
// gate.
func (s *Server) serveStatusFreshnessCausalityLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, true)
}

// serveStatusSemanticExtractionLocal terminates one shared-key
// semantic-extraction GET locally with zero core contact.
func (s *Server) serveStatusSemanticExtractionLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusSemanticExtractionLocalAs(w, r, true)
}

// serveStatusSemanticExtractionLocalAs is the semantic lane's
// testable core: the shared local serve behind the store-ready
// gate. needsStore stays true: the handler's nil-reader
// zero-shape 200 is dead under the library mux (its DB-nil
// answer is the read-failed 500), so a store-less boot answers
// the lane's local 503 here instead.
func (s *Server) serveStatusSemanticExtractionLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, true)
}

// serveStatusOperationsLocal terminates one shared-key
// operations GET locally with zero core contact.
func (s *Server) serveStatusOperationsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusOperationsLocalAs(w, r, true)
}

// serveStatusOperationsLocalAs is the operations lane's testable
// core: the shared local serve behind the store-ready gate.
func (s *Server) serveStatusOperationsLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, true)
}

// serveStatusOperatorControlPlaneLocal terminates one shared-key
// operator-control-plane GET locally with zero core contact.
func (s *Server) serveStatusOperatorControlPlaneLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusOperatorControlPlaneLocalAs(w, r, true)
}

// serveStatusOperatorControlPlaneLocalAs is the control-plane
// lane's testable core: the shared local serve behind the
// store-ready gate.
func (s *Server) serveStatusOperatorControlPlaneLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAs(w, r, allScopes, true)
}
