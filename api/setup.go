// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Setup native-dispatch routes (D10 GET plus W7-writers trio): the
// four pre-auth first-run wizard routes. They are
// registered explicitly OUTSIDE RequireAuth, ahead of the generic
// /api/ proxy, because a fresh deployment has no session, bearer, or
// prior credential to present. Route shapes are confirmed against
// the in-tree SetupHandler.Mount and go/cmd/api/CUTOVER_OWNERSHIP.md
// (Setup family, wireAPI) at the provenance pin: the state check
// plus the claim, admin, and MFA wizard steps under /api/v0/auth/....
// The state GET terminates via the SetupNeeded port (see
// setup_terminate.go); the const stays here so the carve-out reads
// as the same four routes.
const (
	setupStateRoute = "GET /api/v0/auth/setup-state"
	setupClaimRoute = "POST /api/v0/auth/setup/claim"
	setupAdminRoute = "POST /api/v0/auth/setup/admin"
	setupMFARoute   = "POST /api/v0/auth/setup/mfa"
)

// setupMutationRoutes lists the three terminated-writer routes of
// the Setup family in registration order. The setup-state GET is not
// listed here: it terminates via the SetupNeeded port (see
// setup_terminate.go). The carve-out stays exactly four public routes
// (state plus these three, each with its trailing-slash twin).
var setupMutationRoutes = []string{
	setupClaimRoute,
	setupAdminRoute,
	setupMFARoute,
}

// setupWriteThrough is the W7-writers terminated writer for the
// three setup wizard credential POSTs (post-P8): each request answers
// the terminated local 503 with no dest-side gate and no forward —
// no SetupNeeded gate, cache, or synthesized 410 runs beforehand.
// Dest never parses the credential bodies (bootstrap
// username/password, new_password, MFA proof), never logs or
// telemeters them, and never injects the dest shared key as
// Authorization on these routes. The setup-state GET is the only
// setup route that terminates via a port (the SetupNeeded port,
// never touching a credential).
//
// No audit fires on these legs: the terminated writer emits none.
// A family whose handlers emit audit must never be re-implemented
// dest-side without a versioned audit-append contract; this lane
// re-implements nothing.
func (s *Server) setupWriteThrough(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}
