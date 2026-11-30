// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G7a L1 (eshu-hq/eshu-api#606, G6/G7 ruling sections 1, 5, 7 and 9):
// the three SAML login routes switch on the SINGLE G1-G7 compute flag
// (AuthComputeEnvVar) through the G7 seam (api/auth_g7_seam.go) at the
// SAML registration loop they ride (api/router_auth.go):
//
//   - #193 GET /api/v0/auth/saml/providers/{provider_id}/metadata (the SP
//     metadata document: a pure read);
//   - #192 GET .../{provider_id}/login (writes one AuthnRequest row and
//     answers the 302 to the IdP);
//   - #365 POST .../{provider_id}/acs (consumes the AuthnRequest, reserves
//     the replay key, mints the browser session, answers the 303 or 201
//     with the session cookies, and appends the login audit row).
//
// The loop registers exact paths only, so the slash spellings stay on the
// generic relay. Flag OFF every spelling keeps its termination lane byte
// for byte. Flag ON with the G7a library mux (cmd/eshu-api/auth_g7a_boot.go,
// over the saml_login pool) the request bypasses the termination lane and
// the library answers it through the G7 lane (api/auth_g7_budget.go): login
// and ACS through its writer, so a late 2xx or 3xx (the ACS 303 that
// carries the session cookies) passes verbatim; metadata through the G2
// read lane. No relay, no capture, no re-encoding, and no body read (N1):
// the ACS form carries the attacker-controlled SAMLResponse and RelayState,
// and only the library parses them. Flag ON without the mux: the G1 local
// 503, never the relay.
//
// Only these three patterns reach the G7a library
// (TestAuthG7aFlagOnMountsNoOtherRoute), and no pattern is in two waves
// (TestAuthG6G7NoRouteInTwoWaves). The G7a leaf owns this file, its golden,
// api/auth_g7_budget.go, cmd/eshu-api/auth_g7a_boot.go and its fixtures,
// and edits only the body of serveAuthG7Lane in the shared seam.

// authG7aRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g7a.golden.
func authG7aRouteTable() any { return authG7aRoutes }

// authG7aRoutes are the G7a patterns ("<METHOD> <path>") the G7 seam sends
// to the saml_login library mux, in the ruling's order.
var authG7aRoutes = []string{
	d9SAMLMetadata,
	d9SAMLLogin,
	d9SAMLACS,
}

// AuthG7aRoutes returns the G7a route patterns, the single source of truth
// for which requests the G7 seam sends to the G7a library. The boot WARN
// for an unmounted G7a names them from here, so the operator-facing list
// cannot drift from the seam. It returns a copy.
func AuthG7aRoutes() []string { return append([]string(nil), authG7aRoutes...) }

// authG7aRouteSet is authG7aRoutes as a lookup set for the seam.
var authG7aRouteSet = authRouteSet(authG7aRoutes)
