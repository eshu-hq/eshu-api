// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Auth-G7a route set (G6/G7 ruling sections 1 and 9, L1-prep
// eshu-hq/eshu-api#593): the three SAML login routes the G7 seam
// (api/auth_g7_seam.go) sends to the saml_login library mux. Empty until
// the G7a L1 leaf fills it; an empty set keeps every seamed
// registration on its legacy chain. The G7a leaf owns this file, its
// golden, cmd/eshu-api/auth_g7a_boot.go and its fixtures, and never edits
// the shared seam, server, or boot files.

// authG7aRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens: the wave returns its route table here
// and owns testdata/route_table_auth_g7a.golden. Nil until the wave
// lands, which the golden test exempts from the empty-table check.
func authG7aRouteTable() any { return nil }

// authG7aRoutes are the G7a patterns ("<METHOD> <path>") the G7
// seam sends to the saml_login library mux.
var authG7aRoutes []string

// AuthG7aRoutes returns the G7a route patterns, the single source of
// truth for which requests the G7 seam sends to the G7a library. It
// returns a copy.
func AuthG7aRoutes() []string { return append([]string(nil), authG7aRoutes...) }

// authG7aRouteSet is authG7aRoutes as a lookup set for the seam.
var authG7aRouteSet = authRouteSet(authG7aRoutes)
