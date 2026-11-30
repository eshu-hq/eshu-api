// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G6b L1 (eshu-hq/eshu-api#597, G6/G7 ruling sections 1 and 9): the
// four provider-config write routes switch on the SINGLE G1-G7 compute
// flag (AuthComputeEnvVar) through the G6 seam (api/auth_g6_seam.go) at
// the provider-config loop they register in (api/router_auth.go):
//
//   - #340 POST /api/v0/auth/admin/provider-configs (create);
//   - #341 POST .../provider-configs/{provider_config_id} (update);
//   - #344 POST .../provider-configs/{provider_config_id}/revert;
//   - #342 POST .../provider-configs/{provider_config_id}/disable.
//
// Each slash twin rides the same seam. Enable (#343) and test-connection
// (#345) share the loop but belong to G6d (they open the sealed secret and
// call the IdP), and the three GET reads belong to G6c, so the seam keeps
// them off this library.
//
// Flag OFF every spelling keeps its legacy lane byte for byte. Flag ON with
// the G6b library mux (cmd/eshu-api/auth_g6b_boot.go, over the
// provider_write pool) the request bypasses the legacy RequireAuth gate
// and the library judges every credential class itself, answering through
// the write lane (serveAuthLibraryWrite, api/auth_g4_budget.go): no relay,
// no capture, no re-encoding, no body read (N1), and a library 2xx
// committed after the budget passes verbatim. The request bodies carry
// IdP client secrets and SP private keys; the lane never reads them.
// Flag ON without the mux: the G1 local 503, never the relay.
//
// Only these four patterns reach the G6b library
// (TestAuthG6bFlagOnMountsNoOtherRoute), and no pattern is in two waves
// (TestAuthG6G7NoRouteInTwoWaves). The G6b leaf owns this file, its
// golden, cmd/eshu-api/auth_g6b_boot.go and its fixtures, and never edits
// the shared seam, server, or boot files.

// authG6bRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g6b.golden.
func authG6bRouteTable() any { return authG6bRoutes }

// authG6bRoutes are the G6b patterns ("POST <path>") the G6 seam sends to
// the provider_write library mux, in the ruling's order.
var authG6bRoutes = []string{
	providerConfigCreateRoute,
	providerConfigUpdateRoute,
	providerConfigRevertRoute,
	providerConfigDisableRoute,
}

// AuthG6bRoutes returns the G6b route patterns, the single source of
// truth for which requests the G6 seam sends to the G6b library. The boot
// WARN for an unmounted G6b names them from here, so the operator-facing
// list cannot drift from the seam. It returns a copy.
func AuthG6bRoutes() []string { return append([]string(nil), authG6bRoutes...) }

// authG6bRouteSet is authG6bRoutes as a lookup set for the seam.
var authG6bRouteSet = authRouteSet(authG6bRoutes)
