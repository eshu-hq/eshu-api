// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Auth-G5b L1 (eshu-hq/eshu-api#582, G5 ruling sections 1 and 10): the
// eleven operator and first-run routes switch on the SINGLE G1-G7 compute flag
// (AuthComputeEnvVar) through the G5 seam (api/auth_g5_seam.go) at the
// three loops they register in (api/router_auth.go):
//
//   - the d8 gated loop: #352 POST /api/v0/auth/local/bootstrap and #353
//     .../break-glass (shared operator only), #355 .../invitations and the
//     admin user lifecycle, #364 .../users/{user_id}/password, #363
//     .../mfa-reset and #362 .../disable (all-scope admin). Each slash twin
//     rides the same seam except .../invitations/, a d8SlashSkip entry that
//     falls through to the /api/ dispatch fallback (local 401/503 with
//     zero outbound relay, see router_auth.go);
//   - the d8 public loop: #356 POST .../invitations/accept, exact path only;
//   - the setup loop: #367 POST /api/v0/auth/setup/claim, #366 .../admin,
//     and #368 .../mfa, public, each with its slash twin.
//   - the authenticated setup loop: POST /api/v0/auth/setup/complete
//     (core #12776 wizard step 4, added at coreserve v0.9.22) behind
//     requireAuthGate, with its slash twin. Flag ON the library's core
//     SetupHandler requires an all-scope session (403 otherwise).
//
// Flag OFF every spelling keeps its legacy lane byte for byte. Flag ON with
// the G5b library mux (cmd/eshu-api/auth_g5b_boot.go, over the
// identity_write pool) the request bypasses the legacy gates and the
// library judges every credential class itself, answering through the
// write lane (serveAuthLibraryWrite, api/auth_g4_budget.go): no relay, no
// capture, no re-encoding, no body read (N1), and a library 2xx committed
// after the budget passes verbatim, since several of these answers show a
// one-time secret once (an invite code, a break-glass code, the setup
// recovery codes and session). Flag ON without the mux: the G1 local 503,
// never the relay.
//
// Only these eleven patterns reach the G5b library
// (TestAuthG5bFlagOnMountsNoOtherRoute), and no pattern is in two waves
// (TestAuthG5NoRouteInTwoWaves).

// registerAuthG5bWave registers nothing: the eleven G5b patterns are
// entries of the setup, authenticated setup, d8 gated, and d8 public
// tables, whose loops already register them (and their twins), and a
// second registration would panic. The wave rides those loops through
// authG5Seam instead.
func (s *Server) registerAuthG5bWave(*http.ServeMux) {}

// authG5bRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g5b.golden.
func authG5bRouteTable() any { return authG5bRoutes }

// authG5bRoutes are the G5b patterns ("POST <path>") the G5 seam sends to
// the identity_write library mux, in wave order.
var authG5bRoutes = []string{
	d8Bootstrap,
	d8BreakGlass,
	d8InvitationsCreate,
	d8InvitationsAccept,
	d8PasswordReset,
	d8MFAReset,
	d8Disable,
	setupClaimRoute,
	setupAdminRoute,
	setupMFARoute,
	setupCompleteRoute,
}

// AuthG5bRoutes returns the G5b route patterns, the single source of
// truth for which requests the G5 seam sends to the G5b library. The boot
// WARN for an unmounted G5b names them from here, so the operator-facing
// list cannot drift from the seam. It returns a copy.
func AuthG5bRoutes() []string { return append([]string(nil), authG5bRoutes...) }

// authG5bRouteSet is authG5bRoutes as a lookup set for the seam.
var authG5bRouteSet = authRouteSet(authG5bRoutes)
