// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G6d route set (G6/G7 ruling sections 1 and 9, L1-prep
// eshu-hq/eshu-api#593): the two provider-config enable and test-connection routes the G6 seam
// (api/auth_g6_seam.go) sends to the provider_probe library mux. Empty until
// the G6d L1 leaf fills it; an empty set keeps every seamed
// registration on its legacy chain. The G6d leaf owns this file, its
// golden, cmd/eshu-api/auth_g6d_boot.go and its fixtures, and never edits
// the shared seam, server, or boot files.

// authG6dRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens: the wave returns its route table here
// and owns testdata/route_table_auth_g6d.golden. Nil until the wave
// lands, which the golden test exempts from the empty-table check.
func authG6dRouteTable() any { return nil }

// authG6dRoutes are the G6d patterns ("<METHOD> <path>") the G6
// seam sends to the provider_probe library mux.
var authG6dRoutes []string

// AuthG6dRoutes returns the G6d route patterns, the single source of
// truth for which requests the G6 seam sends to the G6d library. It
// returns a copy.
func AuthG6dRoutes() []string { return append([]string(nil), authG6dRoutes...) }

// authG6dRouteSet is authG6dRoutes as a lookup set for the seam.
var authG6dRouteSet = authRouteSet(authG6dRoutes)
