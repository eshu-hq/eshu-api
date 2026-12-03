// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeGraphWaveTerminal picks the terminal behind the code-graph
// wave gate for one codeGraphWave entry: the call-chain route (#372)
// takes its flag switch, while compare, metrics, and routes/callers
// stay on the untouched terminated forward until their own lanes
// land. The gate, the wave table, and the OFF bytes stay frozen.
func (s *Server) codeGraphWaveTerminal(entry codeGraphRoute) http.HandlerFunc {
	switch entry.Path {
	case codeCallChainPath:
		return s.serveCodeCallChainRouted
	default:
		return s.serveCodeGraphTerminated
	}
}
