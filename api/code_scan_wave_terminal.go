// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeScanWaveTerminal picks the terminal behind the code-scan wave
// gate for one codeScanWave entry: the bundles (#371),
// complexity (#375), quality/inspect (#389), and
// imports/investigate (#387) routes take their flag switches.
// The gate, the wave table, and the OFF bytes stay frozen.
func (s *Server) codeScanWaveTerminal(entry codeScanRoute) http.HandlerFunc {
	switch entry.Path {
	case codeBundlesPath:
		return s.serveCodeBundlesRouted
	case codeComplexityPath:
		return s.serveCodeComplexityRouted
	case codeQualityInspectPath:
		return s.serveCodeQualityInspectRouted
	case codeImportsInvestigatePath:
		return s.serveCodeImportsInvestigateRouted
	default:
		return s.serveCodeScanTerminated
	}
}
