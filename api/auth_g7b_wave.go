// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G7b route set (eshu-hq/eshu-api#609, G6/G7 ruling sections 1 and
// 9): the four OIDC and GitHub login routes the G7 seam
// (api/auth_g7_seam.go) sends to the oauth_login library mux:
//
//   - #189 GET /api/v0/auth/oidc/login (OIDC login start);
//   - #188 GET /api/v0/auth/oidc/callback (OIDC callback);
//   - #185 GET /api/v0/auth/github/login (GitHub login start);
//   - #184 GET /api/v0/auth/github/callback (GitHub callback).
//
// The G7b leaf owns this file, its golden, cmd/eshu-api/auth_g7b_boot.go
// and its fixtures, and never edits the shared seam, server, or boot
// files. The mountable form (a fetch-capable mux over the oauth_login
// pool) feeds the upstream login-path injectable HTTP client seam
// (pinned go/coreserve v0.6.1) with the strict internal/idpegress login
// client; while the library is nil the flag-ON lane answers the G1 local
// 503 (never the relay).

// authG7bRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens: the wave returns its route table here
// and owns testdata/route_table_auth_g7b.golden.
func authG7bRouteTable() any { return authG7bRoutes }

// authG7bRoutes are the G7b patterns ("<METHOD> <path>") the G7 seam
// sends to the oauth_login library mux, in the ruling's order.
var authG7bRoutes = []string{
	d9OIDCLogin,
	d9OIDCCallback,
	d9GitHubLogin,
	d9GitHubCallback,
}

// AuthG7bRoutes returns the G7b route patterns, the single source of
// truth for which requests the G7 seam sends to the G7b library. The boot
// WARN for an unmounted G7b names them from here, so the operator-facing
// list cannot drift from the seam. It returns a copy.
func AuthG7bRoutes() []string { return append([]string(nil), authG7bRoutes...) }

// authG7bRouteSet is authG7bRoutes as a lookup set for the seam.
var authG7bRouteSet = authRouteSet(authG7bRoutes)
