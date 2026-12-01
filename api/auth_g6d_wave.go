// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G6d L1 (eshu-hq/eshu-api#603, G6/G7 ruling sections 1, 4 and 9):
// the two provider-config probe routes switch on the SINGLE G1-G7 compute
// flag (AuthComputeEnvVar) through the G6 seam (api/auth_g6_seam.go) at
// the provider-config loop they register in (api/router_auth.go):
//
//   - #343 POST .../provider-configs/{provider_config_id}/enable;
//   - #345 POST .../provider-configs/{provider_config_id}/test-connection.
//
// Each slash twin rides the same seam. Both open the active revision's
// sealed secret with the DEK and call the IdP (OIDC discovery, SAML
// metadata_url, the GitHub API root): test-connection reports the result,
// and enable re-runs the same test synchronously before it flips the
// config active. Create, update, revert and disable share the loop but
// belong to G6b, and the three GET reads belong to G6c, so the seam keeps
// them off this library.
//
// Flag OFF every spelling keeps its legacy lane byte for byte. Flag ON with
// the G6d library mux (cmd/eshu-api/auth_g6d_boot.go, over the
// provider_probe pool) the request bypasses the legacy RequireAuth gate
// and the library judges every credential class itself, answering through
// the write lane (serveAuthLibraryWrite, api/auth_g4_budget.go): no relay,
// no capture, no re-encoding, no body read (N1), and a library 2xx
// committed after the budget passes verbatim. The lane's 4s deadline
// bounds every outbound IdP call; limiter, cache, retry, and
// serialization stay out (ruling section 4). URL and dial guarding is the
// decided G6d exception to ruling N1 (census Egress and SSRF): the guarded
// probe client is the upstream injectable seam (eshu-hq/eshu#11862, pinned
// go/coreserve v0.5.0) fed by the strict internal/idpegress client the
// boot builds, without which the mux does not mount; enforced egress is
// provided by merged eshu-hq/eshu-api#619. Flag ON without the mux: the G1
// local 503, never the relay.
//
// Only these two patterns reach the G6d library
// (TestAuthG6dFlagOnMountsNoOtherRoute), and no pattern is in two waves
// (TestAuthG6G7NoRouteInTwoWaves). The G6d leaf owns this file, its
// golden, cmd/eshu-api/auth_g6d_boot.go and its fixtures, and never edits
// the shared seam, server, or boot files.

// authG6dRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g6d.golden.
func authG6dRouteTable() any { return authG6dRoutes }

// authG6dRoutes are the G6d patterns ("POST <path>") the G6 seam sends to
// the provider_probe library mux, in the ruling's order.
var authG6dRoutes = []string{
	providerConfigEnableRoute,
	providerConfigTestConnectionRoute,
}

// AuthG6dRoutes returns the G6d route patterns, the single source of
// truth for which requests the G6 seam sends to the G6d library. The boot
// WARN for an unmounted G6d names them from here, so the operator-facing
// list cannot drift from the seam. It returns a copy.
func AuthG6dRoutes() []string { return append([]string(nil), authG6dRoutes...) }

// authG6dRouteSet is authG6dRoutes as a lookup set for the seam.
var authG6dRouteSet = authRouteSet(authG6dRoutes)
