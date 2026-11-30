// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G6a L1 (eshu-hq/eshu-api#594, G6/G7 ruling sections 1 and 9): the
// six admin identity and sign-in-policy write routes switch on the SINGLE
// G1-G7 compute flag (AuthComputeEnvVar) through the G6 seam
// (api/auth_g6_seam.go) at the two sites they register at:
//
//   - the admin-identity loop (api/router_auth.go): #357 POST
//     /api/v0/auth/local/invitations/{invite_id}/revoke, #346 POST
//     /api/v0/auth/admin/role-assignments, #347 POST
//     .../role-assignments/revoke, #339 POST
//     /api/v0/auth/admin/idp-group-mappings, and #167 DELETE
//     .../idp-group-mappings/{mapping_ref};
//   - the sign-in-policy single (api/native_singles.go): #316 PATCH
//     /api/v0/auth/admin/sign-in-policy.
//
// Both sites register the trailing-slash twin on the same seamed handler,
// so each twin rides the seam too.
//
// Flag OFF every spelling keeps its legacy lane byte for byte. Flag ON with
// the G6a library mux (cmd/eshu-api/auth_g6a_boot.go, over the admin_write
// pool) the request bypasses the legacy gates and the library judges every
// credential class itself, answering through the write lane
// (serveAuthLibraryWrite, api/auth_g4_budget.go): no relay, no capture, no
// re-encoding, no body or query read (N1), and a library 2xx committed
// after the budget passes verbatim, since each of these answers reports a
// committed write. Flag ON without the mux: the G1 local 503, never the
// relay.
//
// Only these six patterns reach the G6a library
// (TestAuthG6aFlagOnMountsNoOtherRoute), and no pattern is in two waves
// (TestAuthG6G7NoRouteInTwoWaves).

// authG6aRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g6a.golden.
func authG6aRouteTable() any { return authG6aRoutes }

// authG6aRoutes are the G6a patterns ("<METHOD> <path>") the G6 seam sends
// to the admin_write library mux, in the ruling's order.
var authG6aRoutes = []string{
	adminIdentityRevokeInvitationRoute,
	adminIdentityGrantRoleRoute,
	adminIdentityRevokeRoleRoute,
	adminIdentityCreateMappingRoute,
	adminIdentityDeleteMappingRoute,
	signInPolicyRoute,
}

// AuthG6aRoutes returns the G6a route patterns, the single source of truth
// for which requests the G6 seam sends to the G6a library. The boot WARN
// for an unmounted G6a names them from here, so the operator-facing list
// cannot drift from the seam. It returns a copy.
func AuthG6aRoutes() []string { return append([]string(nil), authG6aRoutes...) }

// authG6aRouteSet is authG6aRoutes as a lookup set for the seam.
var authG6aRouteSet = authRouteSet(authG6aRoutes)
