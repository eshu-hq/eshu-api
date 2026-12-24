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
		return s.serveCodeFlowCfgSummaryLocal
	case codeFlowPdgSummaryPath:
		return s.serveCodeFlowPdgSummaryLocal
	case codeFlowReachingDefPath:
		return s.serveCodeFlowReachingDefLocal
	case codeFlowTaintPathPath:
		return s.serveCodeFlowTaintPathLocal
	default:
		return s.serveCodeFlowTerminated
	}
}
