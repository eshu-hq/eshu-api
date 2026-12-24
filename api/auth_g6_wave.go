// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// authG6RouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens. The G6 sub-waves (g6a..g6d) own their
// own tables and golden fragments, so this parent hook stays nil.
func authG6RouteTable() any { return nil }
