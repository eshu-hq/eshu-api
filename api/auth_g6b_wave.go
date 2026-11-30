// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G6b route set (G6/G7 ruling sections 1 and 9, L1-prep
// eshu-hq/eshu-api#593): the four provider-config write routes the G6 seam
// (api/auth_g6_seam.go) sends to the provider_write library mux. Empty until
// the G6b L1 leaf fills it; an empty set keeps every seamed
// registration on its legacy chain. The G6b leaf owns this file, its
// golden, cmd/eshu-api/auth_g6b_boot.go and its fixtures, and never edits
// the shared seam, server, or boot files.

// authG6bRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens: the wave returns its route table here
// and owns testdata/route_table_auth_g6b.golden. Nil until the wave
// lands, which the golden test exempts from the empty-table check.
func authG6bRouteTable() any { return nil }

// authG6bRoutes are the G6b patterns ("<METHOD> <path>") the G6
// seam sends to the provider_write library mux.
var authG6bRoutes []string

// AuthG6bRoutes returns the G6b route patterns, the single source of
// truth for which requests the G6 seam sends to the G6b library. It
// returns a copy.
func AuthG6bRoutes() []string { return append([]string(nil), authG6bRoutes...) }

// authG6bRouteSet is authG6bRoutes as a lookup set for the seam.
var authG6bRouteSet = authRouteSet(authG6bRoutes)
