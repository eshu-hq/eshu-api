// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// registerAuthG5bWave registers the auth G5b wave's routes. It is a
// no-op until that wave lands: the wave adds its route table and gate
// in this file and its frozen test in its own api/auth_g5b_wave_test.go,
// so parallel auth waves never edit the same file.
func (s *Server) registerAuthG5bWave(mux *http.ServeMux) {}

// authG5bRouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens: the wave returns its route table here
// and owns testdata/route_table_auth_g5b.golden. Nil until the wave
// lands, which the golden test exempts from the empty-table check.
func authG5bRouteTable() any { return nil }

// authG5bRoutes are the G5b patterns ("POST <path>") the G5 seam
// (api/auth_g5_seam.go) sends to the identity_write library mux. Empty until the
// G5b L1 leaf fills in its ten routes; an empty table keeps every
// seamed registration on its legacy chain.
var authG5bRoutes []string

// AuthG5bRoutes returns the G5b route patterns, the single source of
// truth for which requests the G5 seam sends to the G5b library. It
// returns a copy.
func AuthG5bRoutes() []string { return append([]string(nil), authG5bRoutes...) }

// authG5bRouteSet is authG5bRoutes as a lookup set for the seam.
var authG5bRouteSet = authRouteSet(authG5bRoutes)
