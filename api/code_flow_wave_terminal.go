// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeFlowWaveTerminal picks the terminal behind the W6a wave gate
// for one codeFlowWave entry: cfg-summary (#383), pdg-summary
// (#384), reaching-def (#385), and taint-path (#386) take their
// flag switches, so every wave entry now has a dark lane behind
// the untouched gate, the wave table, and its OFF bytes.
func (s *Server) codeFlowWaveTerminal(entry codeFlowRoute) http.HandlerFunc {
	switch entry.Path {
	case codeFlowCfgSummaryPath:
		return s.serveCodeFlowCfgSummaryRouted
	case codeFlowPdgSummaryPath:
		return s.serveCodeFlowPdgSummaryRouted
	case codeFlowReachingDefPath:
		return s.serveCodeFlowReachingDefRouted
	case codeFlowTaintPathPath:
		return s.serveCodeFlowTaintPathRouted
	default:
		return s.serveCodeFlowTerminated
	}
}
