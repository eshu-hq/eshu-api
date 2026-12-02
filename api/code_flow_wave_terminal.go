// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeFlowWaveTerminal picks the terminal behind the W6a wave gate
// for one codeFlowWave entry: cfg-summary takes its flag switch
// (satellite eshu-hq/eshu-api#383, api/code_flow_cfg_summary_compute.go);
// pdg-summary, reaching-def, and taint-path keep the core forward,
// serveCodeFlowTerminated, so the gate, the wave table, and the
// OFF bytes stay as they were.
func (s *Server) codeFlowWaveTerminal(entry codeFlowRoute) http.HandlerFunc {
	if entry.Path == codeFlowCfgSummaryPath {
		return s.serveCodeFlowCfgSummaryRouted
	}
	return s.serveCodeFlowTerminated
}
