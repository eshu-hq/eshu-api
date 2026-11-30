// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G6c L1 (eshu-hq/eshu-api#600, G6/G7 ruling sections 1, 2, 7 and 9):
// the three provider-config reads switch on the SINGLE G1-G7 compute flag
// (AuthComputeEnvVar) through the G6 seam (api/auth_g6_seam.go) at the one
// site they register in, the Leaf B wave-gated loop (api/router.go):
//
//   - #177 GET /api/v0/auth/admin/provider-configs;
//   - #178 GET /api/v0/auth/admin/provider-configs/{provider_config_id};
//   - #179 GET /api/v0/auth/admin/provider-configs/{provider_config_id}/revisions.
//
// Each exact path's trailing-slash twin rides the same seamed handler.
//
//   - Flag OFF (default): the seam hands the request to the untouched
//     Leaf B wave gate, so every spelling answers byte for byte as before.
//   - Flag ON with the G6c library mux (cmd/eshu-api/auth_g6c_boot.go,
//     over the provider_read pool, role eshu_api_authlib_provider_read:
//     SELECT only, sealed_secret ciphertext included, never opened) the
//     request bypasses the legacy gate and the library judges every
//     credential class itself, answering through the seam's lane: no
//     relay, no capture, no re-encoding, no body or query read (N1). The
//     library derives has_secret, secret_fingerprint, and key_id from the
//     ciphertext and never returns it.
//   - Flag ON without the mux: the G1 local 503, never the relay.
//
// Only these three patterns reach the G6c library
// (TestAuthG6cFlagOnMountsNoOtherRoute): the other eight Leaf B gated
// routes and every provider-config write stay on their legacy lanes, and
// no pattern is in two waves (TestAuthG6G7NoRouteInTwoWaves). The G6c
// leaf owns this file, its golden, cmd/eshu-api/auth_g6c_boot.go and its
// fixtures, and never edits the shared seam, server, or boot files.

// authG6cRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens; the wave owns
// testdata/route_table_auth_g6c.golden.
func authG6cRouteTable() any { return authG6cRoutes }

// authG6cRoutes are the G6c patterns ("GET <path>") the G6 seam sends to
// the provider_read library mux, in issue order. They are the Leaf B
// wave-gated rows the loop registers, spelled exactly as the loop does.
var authG6cRoutes = []string{
	"GET /api/v0/auth/admin/provider-configs",
	"GET /api/v0/auth/admin/provider-configs/{provider_config_id}",
	"GET /api/v0/auth/admin/provider-configs/{provider_config_id}/revisions",
}

// AuthG6cRoutes returns the G6c route patterns, the single source of
// truth for which requests the G6 seam sends to the G6c library. The boot
// WARN for an unmounted G6c names them from here, so the operator-facing
// list cannot drift from the seam. It returns a copy.
func AuthG6cRoutes() []string { return append([]string(nil), authG6cRoutes...) }

// authG6cRouteSet is authG6cRoutes as a lookup set for the seam.
var authG6cRouteSet = authRouteSet(authG6cRoutes)
