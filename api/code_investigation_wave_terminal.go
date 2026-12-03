// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeInvestigationWaveTerminal picks the terminal behind the W6c
// code-investigation wave gate for one codeInvestigationRoute
// entry: the topics/investigate route (#397) and the
// structure/inventory route (#395) each take their flag switch.
// The gate, the wave table, and the OFF bytes stay frozen.
func (s *Server) codeInvestigationWaveTerminal(entry codeInvestigationRoute) http.HandlerFunc {
	switch entry.Path {
	case codeTopicsInvestigatePath:
		return s.serveCodeTopicsInvestigateRouted
	case codeStructureInventoryPath:
		return s.serveCodeStructureInventoryRouted
	default:
		return s.serveCodeInvestigationTerminated
	}
}
