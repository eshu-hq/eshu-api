// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// deadCodeWaveTerminal picks the terminal behind the dead-code wave
// gate for one deadCodeWave entry: the investigate route (#379)
// takes its flag switch, while scan (#377) and cross-repo (#378)
// stay on the untouched terminated forward until their own lanes
// land. The gate, the wave table, and the OFF bytes stay frozen.
func (s *Server) deadCodeWaveTerminal(entry deadCodeRoute) http.HandlerFunc {
	switch entry.Path {
	case deadCodeInvestigateComputePath:
		return s.serveDeadCodeInvestigateRouted
	default:
		return s.serveDeadCodeTerminated
	}
}
