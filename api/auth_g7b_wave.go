// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G7b route set (G6/G7 ruling sections 1 and 9, L1-prep
// eshu-hq/eshu-api#593): the four OIDC and GitHub login routes the G7 seam
// (api/auth_g7_seam.go) sends to the oauth_login library mux. Empty until
// the G7b L1 leaf fills it; an empty set keeps every seamed
// registration on its legacy chain. The G7b leaf owns this file, its
// golden, cmd/eshu-api/auth_g7b_boot.go and its fixtures, and never edits
// the shared seam, server, or boot files.

// authG7bRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens: the wave returns its route table here
// and owns testdata/route_table_auth_g7b.golden. Nil until the wave
// lands, which the golden test exempts from the empty-table check.
func authG7bRouteTable() any { return nil }

// authG7bRoutes are the G7b patterns ("<METHOD> <path>") the G7
// seam sends to the oauth_login library mux.
var authG7bRoutes []string

// AuthG7bRoutes returns the G7b route patterns, the single source of
// truth for which requests the G7 seam sends to the G7b library. It
// returns a copy.
func AuthG7bRoutes() []string { return append([]string(nil), authG7bRoutes...) }

// authG7bRouteSet is authG7bRoutes as a lookup set for the seam.
var authG7bRouteSet = authRouteSet(authG7bRoutes)
