// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// deadCodeWaveTerminal picks the terminal behind the dead-code wave
// gate for one deadCodeWave entry: the scan route (#377) and the
// investigate route (#379) take their flag switches, while
// cross-repo (#378) stays on the untouched terminated forward
// until its own lane lands. The gate, the wave table, and the OFF
// bytes stay frozen.
func (s *Server) deadCodeWaveTerminal(entry deadCodeRoute) http.HandlerFunc {
	switch entry.Path {
	case deadCodeComputePath:
		return s.serveDeadCodeRouted
	case deadCodeInvestigateComputePath:
		return s.serveDeadCodeInvestigateRouted
	default:
		return s.serveDeadCodeTerminated
	}
}
