// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeGraphWaveTerminal picks the terminal behind the code-graph
// wave gate for one codeGraphWave entry: the compare route (#373)
// takes its flag switch, while call-chain, metrics, and
// routes/callers stay on the untouched terminated forward until
// their own lanes land. The gate, the wave table, and the OFF bytes
// stay frozen.
func (s *Server) codeGraphWaveTerminal(entry codeGraphRoute) http.HandlerFunc {
	switch entry.Path {
	case codeCallChainComparePath:
		return s.serveCodeCallChainCompareRouted
	default:
		return s.serveCodeGraphTerminated
	}
}
