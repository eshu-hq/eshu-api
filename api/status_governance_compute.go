// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// Status PR4 governance leaf (epic #69): #286
// GET /api/v0/status/governance flips onto the PR0 status seam
// (api/status_compute.go) behind the same
// ESHU_API_STATUS_COMPUTE flag — the first status leaf on the
// W8a wave. Its terminal is picked per wave entry by
// w8aWaveTerminal (api/status_compute.go), behind the untouched
// W8a wave gate (w8aReadGate); the other two W8a status routes
// keep serveW8aTerminated (#282 deferred, #287 PR5). The census
// is docs/decisions/status-read-census.md (PR4 section).
//
// The handler's three legs all ride the ONE boot-built mux: the
// operator snapshot and the governance audit summary execute
// through the library over the statusread pool (GovernanceAudit
// is auto-built from CoreServeDeps.DB core-side — no dest
// wiring), and the governance posture comes from
// GovernanceStatusConfigFromEnv over the boot's raw getenv
// (cmd/eshu-api/status_boot.go). Both handler legs are
// nil-guarded, but under the mux the snapshot reader is a
// non-nil guard, so a DB-nil mux answers this route with its
// own governance 500 — the env-only degrade is dead under the
// mux — and the wrapper wires needsStore true: flag ON with no
// probed reader pool answers the lane's local 503 in
// serveStatusLocalAsAuth before the library is touched, never
// that 500, never a degraded env-only 200, and never a relay,
// while the static ingesters list keeps serving from the same
// mux. Flag OFF keeps serveW8aTerminated (the terminated local 503).
// Foreign credential classes fail closed locally at w8aReadGate (the
// gate 401, zero core contact); the claim covers the shared-key class
// only, as on every sibling.
//
// The local core is judged by the W8a lane's own authorizer
// pair (authorizeW8aSharedKey, w8aFamilyDenyMessage) through
// the generalized serveStatusLocalAsAuth — never the D6 pair —
// so the W8a lane names its own authorizer even though the
// pairs are textually identical today.

// statusGovernancePath is the #286 route path the W8a wave
// carries.
const statusGovernancePath = "/api/v0/status/governance"

// serveStatusGovernanceRouted is the flag switch for the
// governance spelling: OFF serves serveW8aTerminated (the terminated
// local 503); ON serves the local lane. The two branches stay
// textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its terminated reader.
func (s *Server) serveStatusGovernanceRouted(w http.ResponseWriter, r *http.Request) {
	if s.statusCompute {
		s.serveStatusGovernanceLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

// serveStatusGovernanceLocal terminates one shared-key
// governance GET locally with zero core contact.
func (s *Server) serveStatusGovernanceLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusGovernanceLocalAs(w, r, true)
}

// serveStatusGovernanceLocalAs is the governance lane's
// testable core: the shared local serve behind the store-ready
// gate, judged by the W8a authorizer pair.
func (s *Server) serveStatusGovernanceLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAsAuth(w, r, allScopes, true, authorizeW8aSharedKey, w8aFamilyDenyMessage)
}
