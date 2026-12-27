// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeComputeLanes holds the local compute handler slots for the
// code-flow and code-stores lanes, embedded in Server so every lane
// keeps its promoted field accessors while api/server.go stays well
// below the file-size cap. A nil handler answers the lane's local 503.
type codeComputeLanes struct {
	codeFlowCfgSummaryHandler        http.Handler
	codeFlowPdgSummaryHandler        http.Handler
	codeFlowReachingDefHandler       http.Handler
	codeFlowTaintPathHandler         http.Handler
	codeStoresHandler                http.Handler
	codeBundlesHandler               http.Handler
	codeCallChainHandler             http.Handler
	codeCallChainCompareHandler      http.Handler
	codeCallGraphMetricsHandler      http.Handler
	codeDetectChangesHandler         http.Handler
	codeRepoMapHandler               http.Handler
	codeComplexityHandler            http.Handler
	codeCypherHandler                http.Handler
	deadCodeHandler                  http.Handler
	deadCodeCrossRepoHandler         http.Handler
	deadCodeInvestigateHandler       http.Handler
	codeDivergenceFindingsHandler    http.Handler
	codeDivergenceInvestigateHandler http.Handler
	codeDivergenceReportHandler      http.Handler
	codeImportsInvestigateHandler    http.Handler
	codeLanguageQueryHandler         http.Handler
	codeQualityInspectHandler        http.Handler
	codeRelationshipsHandler         http.Handler
	codeRelationshipStoryHandler     http.Handler
	codeRouteCallersHandler          http.Handler
	codeSearchHandler                http.Handler
	codeSecretsHandler               http.Handler
	codeStructureInventoryHandler    http.Handler
	codeSymbolSearchHandler          http.Handler
	codeTopicsInvestigateHandler     http.Handler
	codeVisualizeHandler             http.Handler
}
