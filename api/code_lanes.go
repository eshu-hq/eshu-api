// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// codeComputeLanes holds the flag-gated local compute state for the
// code-flow and code-stores dark lanes, embedded in Server so every
// lane keeps its promoted field accessors while api/server.go stays
// well below the file-size cap. The zero value keeps every lane OFF.
type codeComputeLanes struct {
	// codeFlowCfgSummaryCompute is the cfg-summary compute flag
	// (see api/code_flow_cfg_summary_compute.go). Default off: the
	// route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_FLOW_CFG_SUMMARY_COMPUTE at boot.
	codeFlowCfgSummaryCompute bool
	// codeFlowCfgSummaryHandler is the coreserve cfg-summary mount
	// behind the flag-ON lane, built by the boot over the
	// code-flow reader pool. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeFlowCfgSummaryHandler http.Handler
	// codeFlowPdgSummaryCompute is the pdg-summary compute flag
	// (see api/code_flow_pdg_summary_compute.go). Default off: the
	// route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_FLOW_PDG_SUMMARY_COMPUTE at boot.
	codeFlowPdgSummaryCompute bool
	// codeFlowPdgSummaryHandler is the coreserve mount behind the
	// pdg-summary flag-ON lane, built by the boot over the
	// code-flow reader pool. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeFlowPdgSummaryHandler http.Handler
	// codeDivergenceFindingsCompute is the divergence-findings
	// compute flag (see
	// api/code_divergence_findings_compute.go). Default off: the
	// route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE at boot.
	codeDivergenceFindingsCompute bool
	// codeDivergenceFindingsHandler is the coreserve findings mount
	// behind the flag-ON lane, built by the boot over the graph and
	// content pools. Nil is the unconfigured lane: flag-ON calls
	// answer the local 503 and never forward.
	codeDivergenceFindingsHandler http.Handler
	// codeStoresHandler is the shared code-stores mux behind the
	// flag-ON code lanes (see api/code_stores_compute.go). Today it
	// mounts nothing; the per-lane leaves attach their routes. Nil
	// is the unconfigured stores: flag-ON lanes answer the local
	// 503 and never forward.
	codeStoresHandler http.Handler
	// codeFlowTaintPathCompute is the taint-path compute flag (default off).
	codeFlowTaintPathCompute bool
	// codeFlowTaintPathHandler is the coreserve mount behind the
	// taint-path flag-ON lane, built by the boot over the
	// code-flow reader pool. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeFlowTaintPathHandler http.Handler
	codeSecretsCompute       bool         // Secrets lane flag, wired from ESHU_API_CODE_SECRETS_COMPUTE (default off; see code_secrets_compute.go).
	codeSecretsHandler       http.Handler // Secrets lane mount over the shared content reader (nil answers the local 503).
	// codeFlowReachingDefCompute is the reaching-def compute flag (default off).
	codeFlowReachingDefCompute bool
	// codeFlowReachingDefHandler is the coreserve mount behind the
	// reaching-def flag-ON lane, built by the boot over the
	// code-flow reader pool. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeFlowReachingDefHandler http.Handler
	// codeDivergenceReportCompute is the report flag (api/code_divergence_report_compute.go; ESHU_API_CODE_DIVERGENCE_REPORT_COMPUTE). Default off.
	codeDivergenceReportCompute bool
	// codeDivergenceReportHandler is the flag-ON report mount (nil: local 503).
	codeDivergenceReportHandler http.Handler
	codeComplexityCompute       bool         // complexity lane flag; never mounted over a nil reader (see api/code_complexity_compute.go).
	codeComplexityHandler       http.Handler // coreserve mount; nil answers the local 503.
	// deadCodeCompute is the dead-code scan compute flag (default off).
	deadCodeCompute bool
	// deadCodeHandler is the flag-ON dead-code scan mount (nil: local 503).
	deadCodeHandler          http.Handler
	deadCodeCrossRepoCompute bool         // cross-repo compute flag (default off; see code_dead_code_cross_repo_compute.go).
	deadCodeCrossRepoHandler http.Handler // flag-ON cross-repo mount (nil: local 503).
	codeBundlesCompute       bool         // bundles lane flag (see api/code_bundles_compute.go).
	codeBundlesHandler       http.Handler // coreserve mount; nil answers the local 503.
	// codeQualityInspectCompute is the quality-inspect compute flag (default off).
	codeQualityInspectCompute bool
	codeQualityInspectHandler http.Handler
	// codeDivergenceInvestigateCompute is the divergence-investigate compute flag wired
	// from ESHU_API_CODE_DIVERGENCE_INVESTIGATE_COMPUTE
	// (api/code_divergence_investigate_compute.go). Default off.
	codeDivergenceInvestigateCompute bool
	// codeDivergenceInvestigateHandler is the flag-ON investigate mount (nil: local 503).
	codeDivergenceInvestigateHandler http.Handler
	// codeSearchCompute is the search compute flag
	// (api/code_search_compute.go; ESHU_API_CODE_SEARCH_COMPUTE). Default off.
	codeSearchCompute bool
	// codeSearchHandler is the flag-ON search mount (nil: local 503).
	codeSearchHandler http.Handler
	// deadCodeInvestigateCompute is the dead-code investigate
	// compute flag (see
	// api/code_dead_code_investigate_compute.go). Default off: the
	// route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_DEAD_CODE_INVESTIGATE_COMPUTE at boot.
	deadCodeInvestigateCompute bool
	// deadCodeInvestigateHandler is the coreserve investigate mount
	// behind the flag-ON lane, built by the boot over the opened
	// content pool. Nil is the unconfigured lane: flag-ON calls
	// answer the local 503 and never forward.
	deadCodeInvestigateHandler http.Handler
	// codeCallChainCompute is the call-chain compute flag (see
	// api/code_call_chain_compute.go). Default off: the route keeps
	// its core forward. The binary wires it from
	// ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPUTE at boot.
	codeCallChainCompute bool
	// codeCallChainHandler is the coreserve mount behind the
	// call-chain flag-ON lane, built by the boot over the
	// already-opened graph stores. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeCallChainHandler http.Handler
	// codeLanguageQueryCompute is the language-query flag (api/code_language_query_compute.go; ESHU_API_CODE_LANGUAGE_QUERY_COMPUTE). Default off.
	codeLanguageQueryCompute bool
	// codeLanguageQueryHandler is the flag-ON language-query mount (nil: local 503).
	codeLanguageQueryHandler http.Handler
	// codeTopicsInvestigateCompute is the topics-investigate
	// compute flag (see
	// api/code_topics_investigate_compute.go). Default off: the
	// route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_TOPICS_INVESTIGATE_COMPUTE at boot.
	codeTopicsInvestigateCompute bool
	// codeTopicsInvestigateHandler is the coreserve mount behind
	// the topics-investigate flag-ON lane, built by the boot over
	// the content reader pool. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeTopicsInvestigateHandler http.Handler
	// codeVisualizeCompute is the visualize compute flag (see
	// api/code_visualize_compute.go). Default off: the route keeps
	// its core forward. The binary wires it from
	// ESHU_API_CODE_VISUALIZE_COMPUTE at boot.
	codeVisualizeCompute bool
	// codeVisualizeHandler is the coreserve visualize mount behind
	// the flag-ON lane, built by buildCodeVisualizeHandler over the
	// already-opened graph. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeVisualizeHandler http.Handler
	// codeStructureInventoryCompute is the structure-inventory
	// compute flag (see
	// api/code_structure_inventory_compute.go). Default off: the
	// route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_STRUCTURE_INVENTORY_COMPUTE at boot.
	codeStructureInventoryCompute bool
	// codeStructureInventoryHandler is the coreserve mount behind
	// the structure-inventory flag-ON lane, built by the boot over
	// the content reader pool. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeStructureInventoryHandler http.Handler
	// codeRelationshipsCompute is the relationships compute flag
	// (see api/code_relationships_compute.go). Default off: the
	// route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_RELATIONSHIPS_COMPUTE at boot.
	codeRelationshipsCompute bool
	// codeRelationshipsHandler is the coreserve mount behind the
	// relationships flag-ON lane, built by the boot over the
	// already-opened stores. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeRelationshipsHandler http.Handler
	// codeRelationshipStoryCompute is the relationship-story compute
	// flag (see api/code_relationship_story_compute.go). Default
	// off: the route keeps its core forward. The binary wires it
	// from ESHU_API_CODE_RELATIONSHIPS_STORY_COMPUTE at boot.
	codeRelationshipStoryCompute bool
	// codeRelationshipStoryHandler is the coreserve story mount
	// behind the flag-ON lane, built by the boot over the
	// already-opened stores. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeRelationshipStoryHandler http.Handler
	// codeSymbolSearchCompute is the symbol-search compute flag
	// (api/code_symbol_search_compute.go; ESHU_API_CODE_SYMBOL_SEARCH_COMPUTE). Default off.
	codeSymbolSearchCompute bool
	// codeSymbolSearchHandler is the flag-ON symbol-search mount (nil: local 503).
	codeSymbolSearchHandler http.Handler
	// codeRouteCallersCompute is the routes-callers compute flag
	// (see api/code_routes_callers_compute.go). Default off: the
	// route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_GRAPH_ROUTES_CALLERS_COMPUTE at boot.
	codeRouteCallersCompute bool
	// codeRouteCallersHandler is the coreserve mount behind the
	// routes-callers flag-ON lane, built by the boot over the
	// already-opened graph stores. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeRouteCallersHandler http.Handler
	// codeImportsInvestigateCompute is the imports-investigate
	// compute flag (see api/code_imports_investigate_compute.go).
	// Default off: the route keeps its core forward. The binary
	// wires it from ESHU_API_CODE_SCAN_IMPORTS_INVESTIGATE_COMPUTE at
	// boot.
	codeImportsInvestigateCompute bool
	// codeImportsInvestigateHandler is the coreserve mount behind
	// the imports-investigate flag-ON lane, built by the boot
	// over the graph reader (never over a nil reader: nil leaves
	// the lane unconfigured). Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeImportsInvestigateHandler http.Handler
	// codeCallGraphMetricsCompute is the call-graph-metrics compute
	// flag (see api/code_call_graph_metrics_compute.go). Default off:
	// the route keeps its core forward. The binary wires it from
	// ESHU_API_CODE_GRAPH_CALL_GRAPH_METRICS_COMPUTE at boot.
	codeCallGraphMetricsCompute bool
	// codeCallGraphMetricsHandler is the coreserve mount behind the
	// call-graph-metrics flag-ON lane, built by the boot over the
	// already-opened graph stores. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeCallGraphMetricsHandler http.Handler
	// codeCypherCompute is the cypher compute flag (see
	// api/code_cypher_compute.go). Default off: the route keeps its
	// core forward. The binary wires it from
	// ESHU_API_CODE_CYPHER_COMPUTE at boot.
	codeCypherCompute bool
	// codeCypherHandler is the coreserve cypher mount behind the
	// flag-ON lane, built by buildCodeCypherHandler over the
	// already-opened graph. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeCypherHandler http.Handler
	// codeCallChainCompareCompute is the call-chain compare compute
	// flag (see api/code_call_chain_compare_compute.go). Default
	// off: the route keeps its core forward. The binary wires it
	// from ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPARE_COMPUTE at boot.
	codeCallChainCompareCompute bool
	// codeCallChainCompareHandler is the coreserve compare mount
	// behind the flag-ON lane, built by the boot over the
	// already-opened graph stores. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	codeCallChainCompareHandler http.Handler
}
