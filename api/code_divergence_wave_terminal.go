// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeDivergenceWaveTerminal picks the terminal behind the wave
// gate for one codeDivergenceWave entry: report (#382) takes its
// flag switch, so the report route has a dark lane behind the
// untouched gate, the wave table, and its OFF bytes. Findings
// (#380) and investigate (#381) keep the terminated forward until
// their own lanes land.
func (s *Server) codeDivergenceWaveTerminal(entry codeDivergenceRoute) http.HandlerFunc {
	switch entry.Path {
	case codeDivergenceReportLanePath:
		return s.serveCodeDivergenceReportRouted
	default:
		return s.serveCodeDivergenceTerminated
	}
}
