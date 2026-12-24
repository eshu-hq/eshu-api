// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// authG7RouteTable is the wave's route-table probe hook for
// TestAuthWaveRouteTableGoldens. The G7 sub-waves (g7a, g7b) own their
// own tables and golden fragments, so this parent hook stays nil.
func authG7RouteTable() any { return nil }
