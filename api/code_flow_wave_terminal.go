// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeFlowWaveTerminal picks the terminal behind the W6a wave gate
// for one codeFlowWave entry: cfg-summary (#383) and pdg-summary
// (#384) take their flag switches; reaching-def and taint-path keep
// the core forward, serveCodeFlowTerminated, so the gate, the wave
// table, and the OFF bytes stay as they were.
func (s *Server) codeFlowWaveTerminal(entry codeFlowRoute) http.HandlerFunc {
	switch entry.Path {
	case codeFlowCfgSummaryPath:
		return s.serveCodeFlowCfgSummaryRouted
	case codeFlowPdgSummaryPath:
		return s.serveCodeFlowPdgSummaryRouted
	default:
		return s.serveCodeFlowTerminated
	}
}
