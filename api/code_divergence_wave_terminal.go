// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeDivergenceWaveTerminal picks the terminal behind the wave
// gate for one codeDivergenceWave entry: findings (#380) and
// investigate (#381) take their flag switches, so both routes have
// dark lanes behind the untouched gate, the wave table, and their
// OFF bytes. Report (#382) keeps the terminated forward until its
// own lane lands.
func (s *Server) codeDivergenceWaveTerminal(entry codeDivergenceRoute) http.HandlerFunc {
	switch entry.Path {
	case codeDivergenceFindingsLanePath:
		return s.serveCodeDivergenceFindingsRouted
	case codeDivergenceInvestigateLanePath:
		return s.serveCodeDivergenceInvestigateRouted
	default:
		return s.serveCodeDivergenceTerminated
	}
}
