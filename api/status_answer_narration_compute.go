// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// Status #282 answer-narration leaf (epic #69):
// GET /api/v0/status/answer-narration flips onto the status seam
// (api/status_compute.go) behind ESHU_API_STATUS_COMPUTE — the third
// and final W8a status leaf alongside #286 governance and #287
// hosted-readiness. Its terminal is picked per wave entry by
// w8aWaveTerminal (api/status_compute.go), behind the untouched W8a
// wave gate (w8aReadGate).
//
// Boot runs coreserve.BuildAsk once before status_boot whenever either
// ESHU_API_STATUS_COMPUTE or ESHU_API_ASK_COMPUTE is ON and threads
// AskResult.NarrationPosture() into CoreServeDeps.NarrationPosture
// (cmd/eshu-api/status_boot.go). When NarrationPosture is non-nil, the
// coreserve status handler resolves the governed narration posture
// directly without touching DB or Graph, so this wrapper wires
// needsStore=false and needsGraph=false (no DB or Graph handle
// required). Flag OFF keeps serveW8aTerminated byte for byte. Foreign
// credential classes still reach core through w8aReadGate; the claim
// covers the shared-key class only.
//
// The local core is judged by the W8a lane's own authorizer pair
// (authorizeW8aSharedKey, w8aFamilyDenyMessage) through
// serveStatusLocalAsAuth.

// statusAnswerNarrationPath is the #282 route path the W8a wave carries.
const statusAnswerNarrationPath = "/api/v0/status/answer-narration"

// serveStatusAnswerNarrationRouted is the flag switch for the
// answer-narration spelling: OFF serves the W8a core forward untouched;
// ON serves the local lane. The two branches stay textually separate so
// the zero-core census certifies the ON lane core-free while the OFF
// lane keeps its documented forward.
func (s *Server) serveStatusAnswerNarrationRouted(w http.ResponseWriter, r *http.Request) {
	if s.statusCompute {
		s.serveStatusAnswerNarrationLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

// serveStatusAnswerNarrationLocal terminates one shared-key
// answer-narration GET locally with zero core contact.
func (s *Server) serveStatusAnswerNarrationLocal(w http.ResponseWriter, r *http.Request) {
	s.serveStatusAnswerNarrationLocalAs(w, r, true)
}

// serveStatusAnswerNarrationLocalAs is the answer-narration lane's
// testable core: the shared local serve with no store or graph need
// (NarrationPosture resolves in-process), judged by the W8a authorizer
// pair.
func (s *Server) serveStatusAnswerNarrationLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveStatusLocalAsAuth(w, r, allScopes, false, authorizeW8aSharedKey, w8aFamilyDenyMessage)
}
