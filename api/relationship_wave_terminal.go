// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// relationshipWaveTerminal picks the terminal behind the G-b wave
// gate for one relationshipWave entry: /code/relationships (#390)
// and /code/relationships/story (#391) each take their flag switch,
// so each dark lane sits behind the untouched gate, the wave table,
// and its OFF bytes.
func (s *Server) relationshipWaveTerminal(entry relationshipRoute) http.HandlerFunc {
	switch entry.Path {
	case codeRelationshipsPath:
		return s.serveCodeRelationshipsRouted
	case codeRelationshipStoryPath:
		return s.serveCodeRelationshipStoryRouted
	default:
		return s.serveRelationshipTerminated
	}
}
