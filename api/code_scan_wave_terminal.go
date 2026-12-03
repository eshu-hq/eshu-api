// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeScanWaveTerminal picks the terminal behind the code-scan wave
// gate for one codeScanWave entry: the complexity route (#375)
// takes its flag switch, while bundles, quality/inspect, and
// imports/investigate stay on the untouched terminated forward
// until their own lanes land. The gate, the wave table, and the
// OFF bytes stay frozen.
func (s *Server) codeScanWaveTerminal(entry codeScanRoute) http.HandlerFunc {
	switch entry.Path {
	case codeComplexityPath:
		return s.serveCodeComplexityRouted
	default:
		return s.serveCodeScanTerminated
	}
}
