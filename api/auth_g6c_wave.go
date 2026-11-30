// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G6c route set (G6/G7 ruling sections 1 and 9, L1-prep
// eshu-hq/eshu-api#593): the three provider-config read routes the G6 seam
// (api/auth_g6_seam.go) sends to the provider_read library mux. Empty until
// the G6c L1 leaf fills it; an empty set keeps every seamed
// registration on its legacy chain. The G6c leaf owns this file, its
// golden, cmd/eshu-api/auth_g6c_boot.go and its fixtures, and never edits
// the shared seam, server, or boot files.

// authG6cRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens: the wave returns its route table here
// and owns testdata/route_table_auth_g6c.golden. Nil until the wave
// lands, which the golden test exempts from the empty-table check.
func authG6cRouteTable() any { return nil }

// authG6cRoutes are the G6c patterns ("<METHOD> <path>") the G6
// seam sends to the provider_read library mux.
var authG6cRoutes []string

// AuthG6cRoutes returns the G6c route patterns, the single source of
// truth for which requests the G6 seam sends to the G6c library. It
// returns a copy.
func AuthG6cRoutes() []string { return append([]string(nil), authG6cRoutes...) }

// authG6cRouteSet is authG6cRoutes as a lookup set for the seam.
var authG6cRouteSet = authRouteSet(authG6cRoutes)
