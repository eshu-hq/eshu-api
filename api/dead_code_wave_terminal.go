// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// deadCodeWaveTerminal picks the terminal behind the dead-code wave
// gate for one deadCodeWave entry: the scan route (#377) takes its
// flag switch, while cross-repo (#378) and investigate (#379) stay
// on the untouched terminated forward until their own lanes land.
// The gate, the wave table, and the OFF bytes stay frozen.
func (s *Server) deadCodeWaveTerminal(entry deadCodeRoute) http.HandlerFunc {
	switch entry.Path {
	case deadCodeComputePath:
		return s.serveDeadCodeRouted
	default:
		return s.serveDeadCodeTerminated
	}
}
