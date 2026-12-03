// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeInvestigationWaveTerminal picks the terminal behind the W6c
// code-investigation wave gate for one codeInvestigationRoute
// entry: the structure/inventory route (#395) takes its flag switch,
// while topics/investigate (#397) stays on the untouched terminated
// forward until its own lane lands. The gate, the wave table, and
// the OFF bytes stay frozen.
func (s *Server) codeInvestigationWaveTerminal(entry codeInvestigationRoute) http.HandlerFunc {
	switch entry.Path {
	case codeStructureInventoryPath:
		return s.serveCodeStructureInventoryRouted
	default:
		return s.serveCodeInvestigationTerminated
	}
}
