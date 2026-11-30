// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G6a route set (G6/G7 ruling sections 1 and 9, L1-prep
// eshu-hq/eshu-api#593): the six admin identity and sign-in-policy write routes the G6 seam
// (api/auth_g6_seam.go) sends to the admin_write library mux. Empty until
// the G6a L1 leaf fills it; an empty set keeps every seamed
// registration on its legacy chain. The G6a leaf owns this file, its
// golden, cmd/eshu-api/auth_g6a_boot.go and its fixtures, and never edits
// the shared seam, server, or boot files.

// authG6aRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens: the wave returns its route table here
// and owns testdata/route_table_auth_g6a.golden. Nil until the wave
// lands, which the golden test exempts from the empty-table check.
func authG6aRouteTable() any { return nil }

// authG6aRoutes are the G6a patterns ("<METHOD> <path>") the G6
// seam sends to the admin_write library mux.
var authG6aRoutes []string

// AuthG6aRoutes returns the G6a route patterns, the single source of
// truth for which requests the G6 seam sends to the G6a library. It
// returns a copy.
func AuthG6aRoutes() []string { return append([]string(nil), authG6aRoutes...) }

// authG6aRouteSet is authG6aRoutes as a lookup set for the seam.
var authG6aRouteSet = authRouteSet(authG6aRoutes)
