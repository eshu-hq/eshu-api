// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeScanWaveTerminal picks the terminal behind the code-scan wave
// gate for one codeScanWave entry: the complexity route (#375)
// and the imports/investigate route (#387) take their flag
// switches, while bundles and quality/inspect stay on the
// untouched terminated forward
// until their own lanes land. The gate, the wave table, and the
// OFF bytes stay frozen.
func (s *Server) codeScanWaveTerminal(entry codeScanRoute) http.HandlerFunc {
	switch entry.Path {
	case codeComplexityPath:
		return s.serveCodeComplexityRouted
	case codeImportsInvestigatePath:
		return s.serveCodeImportsInvestigateRouted
	default:
		return s.serveCodeScanTerminated
	}
}
