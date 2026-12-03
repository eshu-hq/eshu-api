// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// deadCodeWaveTerminal picks the terminal behind the dead-code wave
// gate for one deadCodeRoute entry: each of scan (#377),
// cross-repo (#378), and investigate (#379) takes its own flag
// switch behind the untouched gate. The gate, the wave table, and
// the OFF bytes stay frozen.
func (s *Server) deadCodeWaveTerminal(entry deadCodeRoute) http.HandlerFunc {
	switch entry.Path {
	case deadCodeComputePath:
		return s.serveDeadCodeRouted
	case deadCodeCrossRepoComputePath:
		return s.serveDeadCodeCrossRepoRouted
	case deadCodeInvestigateComputePath:
		return s.serveDeadCodeInvestigateRouted
	default:
		return s.serveDeadCodeTerminated
	}
}
