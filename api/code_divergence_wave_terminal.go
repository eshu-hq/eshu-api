// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeDivergenceWaveTerminal picks the terminal behind the wave
// gate for one codeDivergenceRoute entry: report (#382) and
// investigate (#381) each take their flag switch, so both routes
// have a dark lane behind the untouched gate, the wave table,
// and their OFF bytes. Findings (#380) keeps the terminated
// forward until its own lane lands.
func (s *Server) codeDivergenceWaveTerminal(entry codeDivergenceRoute) http.HandlerFunc {
	switch entry.Path {
	case codeDivergenceReportLanePath:
		return s.serveCodeDivergenceReportRouted
	case codeDivergenceInvestigateLanePath:
		return s.serveCodeDivergenceInvestigateRouted
	default:
		return s.serveCodeDivergenceTerminated
	}
}
