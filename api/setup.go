// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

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

// setupCompleteRoute is wizard step 4 (core #12776): the authenticated
// owner/all-scope seal that records setup_completed_at. Unlike the four
// pre-auth routes above it is NOT part of the public carve-out: it
// registers behind requireAuthGate, and hands it to the G5b library,
// whose core SetupHandler requires an all-scope session itself.
const setupCompleteRoute = "POST /api/v0/auth/setup/complete"

// setupAuthenticatedRoutes lists the authenticated Setup routes: step 4
// only. Its registration loop seams each entry like setupMutationRoutes,
// behind requireAuthGate instead of the public carve-out.
var setupAuthenticatedRoutes = []string{setupCompleteRoute}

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
