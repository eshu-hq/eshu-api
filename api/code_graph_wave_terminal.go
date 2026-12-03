// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeGraphWaveTerminal picks the terminal behind the code-graph
// wave gate for one codeGraphWave entry: the call-graph-metrics
// route (#374), the compare route (#373), and the routes-callers
// route (#392) each take their flag switch, while call-chain stays
// on the untouched terminated forward until its own lane lands.
// The gate, the wave table, and the OFF bytes stay frozen.
func (s *Server) codeGraphWaveTerminal(entry codeGraphRoute) http.HandlerFunc {
	switch entry.Path {
	case codeCallGraphMetricsPath:
		return s.serveCodeCallGraphMetricsRouted
	case codeCallChainComparePath:
		return s.serveCodeCallChainCompareRouted
	case codeRouteCallersPath:
		return s.serveCodeRouteCallersRouted
	default:
		return s.serveCodeGraphTerminated
	}
}
