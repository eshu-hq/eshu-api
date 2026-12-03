// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeDivergenceWaveTerminal picks the terminal behind the wave
// gate for one codeDivergenceWave entry: findings (#380) takes its
// flag switch, so the findings route has a dark lane behind the
// untouched gate, the wave table, and its OFF bytes. Investigate
// (#381) and report (#382) keep the terminated forward until
// their own lanes land.
func (s *Server) codeDivergenceWaveTerminal(entry codeDivergenceRoute) http.HandlerFunc {
	switch entry.Path {
	case codeDivergenceFindingsLanePath:
		return s.serveCodeDivergenceFindingsRouted
	default:
		return s.serveCodeDivergenceTerminated
	}
}
