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
