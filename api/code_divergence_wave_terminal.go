// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeDivergenceWaveTerminal picks the terminal behind the wave
// gate for one codeDivergenceRoute entry: investigate (#381)
// takes its flag switch, so the investigate route has a dark lane
// behind the untouched gate, the wave table, and its OFF bytes.
// Findings (#380) and report (#382) keep the terminated forward
// until their own lanes land.
func (s *Server) codeDivergenceWaveTerminal(entry codeDivergenceRoute) http.HandlerFunc {
	switch entry.Path {
	case codeDivergenceInvestigateLanePath:
		return s.serveCodeDivergenceInvestigateRouted
	default:
		return s.serveCodeDivergenceTerminated
	}
}
