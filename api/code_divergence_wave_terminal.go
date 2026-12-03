// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeDivergenceWaveTerminal picks the terminal behind the wave
// gate for one codeDivergenceRoute entry: report (#382), findings
// (#380), and investigate (#381) each take their flag switch, so
// all three routes have a dark lane behind the untouched gate,
// the wave table, and their OFF bytes.
func (s *Server) codeDivergenceWaveTerminal(entry codeDivergenceRoute) http.HandlerFunc {
	switch entry.Path {
	case codeDivergenceReportLanePath:
		return s.serveCodeDivergenceReportRouted
	case codeDivergenceFindingsLanePath:
		return s.serveCodeDivergenceFindingsRouted
	case codeDivergenceInvestigateLanePath:
		return s.serveCodeDivergenceInvestigateRouted
	default:
		return s.serveCodeDivergenceTerminated
	}
}
