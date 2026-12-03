// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeInvestigationWaveTerminal picks the terminal behind the W6c
// investigation wave gate for one codeInvestigationWave entry: the
// topics/investigate route (#397) takes its flag switch, while
// structure/inventory (#395) stays on the untouched terminated
// forward until its own lane lands. The gate, the wave table, and
// the OFF bytes stay frozen.
func (s *Server) codeInvestigationWaveTerminal(entry codeInvestigationRoute) http.HandlerFunc {
	switch entry.Path {
	case codeTopicsInvestigatePath:
		return s.serveCodeTopicsInvestigateRouted
	default:
		return s.serveCodeInvestigationTerminated
	}
}
