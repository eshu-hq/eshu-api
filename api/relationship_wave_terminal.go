// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// relationshipWaveTerminal picks the terminal behind the G-b wave
// gate for one relationshipWave entry: /code/relationships (#390)
// takes its flag switch, so the dark lane sits behind the
// untouched gate, the wave table, and its OFF bytes;
// /code/relationships/story (#391) keeps the terminated forward
// until its own leaf lands.
func (s *Server) relationshipWaveTerminal(entry relationshipRoute) http.HandlerFunc {
	switch entry.Path {
	case codeRelationshipsPath:
		return s.serveCodeRelationshipsRouted
	default:
		return s.serveRelationshipTerminated
	}
}
