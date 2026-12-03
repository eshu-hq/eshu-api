// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Canonical compute flags for the 24 code dark lanes (epic #69):
// every route under /api/v0/code except the four code-flow routes
// (which keep their own ESHU_API_CODE_FLOW_*_COMPUTE flags in
// api/code_flow_*_compute.go). A lane is its flag, its handler
// slot (added by the lane leaf), and its two fixed messages; the
// shared code-stores runtime (cmd/eshu-api/code_stores_boot.go)
// opens once when ANY flag below is on.
//
// Flag names derive from the route path: ESHU_API_CODE_ plus the
// path segments uppercased with / and - folded to _. The 24 names
// are canonical per-lane literals pinned by
// TestCodeStoresComputeFlagsAreCanonical (route order); only the
// exact listed value arms a lane. OFF (default)
// is byte-for-byte today's behavior: the route keeps its core
// forward. "1" or "true" (trimmed, case-insensitive) switches the
// shared-key class to local computation. Rollback for every lane
// is its one boolean.
const (
	// CodeBundlesComputeEnvVar gates POST /api/v0/code/bundles.
	CodeBundlesComputeEnvVar = "ESHU_API_CODE_SCAN_BUNDLES_COMPUTE"
	// CodeCallChainComputeEnvVar gates POST /api/v0/code/call-chain.
	CodeCallChainComputeEnvVar = "ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPUTE"
	// CodeCallChainCompareComputeEnvVar gates POST
	// /api/v0/code/call-chain/compare.
	CodeCallChainCompareComputeEnvVar = "ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPARE_COMPUTE"
	// CodeCallGraphMetricsComputeEnvVar gates POST
	// /api/v0/code/call-graph/metrics.
	CodeCallGraphMetricsComputeEnvVar = "ESHU_API_CODE_GRAPH_CALL_GRAPH_METRICS_COMPUTE"
	// CodeComplexityComputeEnvVar gates POST /api/v0/code/complexity.
	CodeComplexityComputeEnvVar = "ESHU_API_CODE_SCAN_COMPLEXITY_COMPUTE"
	// CodeCypherComputeEnvVar gates POST /api/v0/code/cypher.
	CodeCypherComputeEnvVar = "ESHU_API_CODE_CYPHER_COMPUTE"
	// CodeDeadCodeComputeEnvVar gates POST /api/v0/code/dead-code.
	CodeDeadCodeComputeEnvVar = "ESHU_API_CODE_DEAD_CODE_COMPUTE"
	// CodeDeadCodeCrossRepoComputeEnvVar gates POST
	// /api/v0/code/dead-code/cross-repo.
	CodeDeadCodeCrossRepoComputeEnvVar = "ESHU_API_CODE_DEAD_CODE_CROSS_REPO_COMPUTE"
	// CodeDeadCodeInvestigateComputeEnvVar gates POST
	// /api/v0/code/dead-code/investigate.
	CodeDeadCodeInvestigateComputeEnvVar = "ESHU_API_CODE_DEAD_CODE_INVESTIGATE_COMPUTE"
	// CodeDivergenceFindingsComputeEnvVar gates POST
	// /api/v0/code/divergence/findings.
	CodeDivergenceFindingsComputeEnvVar = "ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE"
	// CodeDivergenceInvestigateComputeEnvVar gates POST
	// /api/v0/code/divergence/investigate.
	CodeDivergenceInvestigateComputeEnvVar = "ESHU_API_CODE_DIVERGENCE_INVESTIGATE_COMPUTE"
	// CodeDivergenceReportComputeEnvVar gates POST
	// /api/v0/code/divergence/report.
	CodeDivergenceReportComputeEnvVar = "ESHU_API_CODE_DIVERGENCE_REPORT_COMPUTE"
	// CodeImportsInvestigateComputeEnvVar gates POST
	// /api/v0/code/imports/investigate.
	CodeImportsInvestigateComputeEnvVar = "ESHU_API_CODE_SCAN_IMPORTS_INVESTIGATE_COMPUTE"
	// CodeLanguageQueryComputeEnvVar gates POST
	// /api/v0/code/language-query.
	CodeLanguageQueryComputeEnvVar = "ESHU_API_CODE_LANGUAGE_QUERY_COMPUTE"
	// CodeQualityInspectComputeEnvVar gates POST
	// /api/v0/code/quality/inspect.
	CodeQualityInspectComputeEnvVar = "ESHU_API_CODE_SCAN_QUALITY_INSPECT_COMPUTE"
	// CodeRelationshipsComputeEnvVar gates POST
	// /api/v0/code/relationships.
	CodeRelationshipsComputeEnvVar = "ESHU_API_CODE_RELATIONSHIPS_COMPUTE"
	// CodeRelationshipsStoryComputeEnvVar gates POST
	// /api/v0/code/relationships/story.
	CodeRelationshipsStoryComputeEnvVar = "ESHU_API_CODE_RELATIONSHIPS_STORY_COMPUTE"
	// CodeRoutesCallersComputeEnvVar gates POST
	// /api/v0/code/routes/callers.
	CodeRoutesCallersComputeEnvVar = "ESHU_API_CODE_GRAPH_ROUTES_CALLERS_COMPUTE"
	// CodeSearchComputeEnvVar gates POST /api/v0/code/search.
	CodeSearchComputeEnvVar = "ESHU_API_CODE_SEARCH_COMPUTE"
	// CodeSecuritySecretsInvestigateComputeEnvVar gates POST
	// /api/v0/code/security/secrets/investigate.
	CodeSecuritySecretsInvestigateComputeEnvVar = "ESHU_API_CODE_SECRETS_COMPUTE"
	// CodeStructureInventoryComputeEnvVar gates POST
	// /api/v0/code/structure/inventory.
	CodeStructureInventoryComputeEnvVar = "ESHU_API_CODE_STRUCTURE_INVENTORY_COMPUTE"
	// CodeSymbolsSearchComputeEnvVar gates POST
	// /api/v0/code/symbols/search.
	CodeSymbolsSearchComputeEnvVar = "ESHU_API_CODE_SYMBOL_SEARCH_COMPUTE"
	// CodeTopicsInvestigateComputeEnvVar gates POST
	// /api/v0/code/topics/investigate.
	CodeTopicsInvestigateComputeEnvVar = "ESHU_API_CODE_TOPICS_INVESTIGATE_COMPUTE"
	// CodeVisualizeComputeEnvVar gates POST /api/v0/code/visualize.
	CodeVisualizeComputeEnvVar = "ESHU_API_CODE_VISUALIZE_COMPUTE"
)

// codeStoresComputeEnvVars is the canonical list of the 24 code
// dark-lane compute flags, in route order. The shared stores
// runtime opens when any of them is on; per-lane leaves read their
// own entry and wire their own route.
var codeStoresComputeEnvVars = [...]string{
	CodeBundlesComputeEnvVar,
	CodeCallChainComputeEnvVar,
	CodeCallChainCompareComputeEnvVar,
	CodeCallGraphMetricsComputeEnvVar,
	CodeComplexityComputeEnvVar,
	CodeCypherComputeEnvVar,
	CodeDeadCodeComputeEnvVar,
	CodeDeadCodeCrossRepoComputeEnvVar,
	CodeDeadCodeInvestigateComputeEnvVar,
	CodeDivergenceFindingsComputeEnvVar,
	CodeDivergenceInvestigateComputeEnvVar,
	CodeDivergenceReportComputeEnvVar,
	CodeImportsInvestigateComputeEnvVar,
	CodeLanguageQueryComputeEnvVar,
	CodeQualityInspectComputeEnvVar,
	CodeRelationshipsComputeEnvVar,
	CodeRelationshipsStoryComputeEnvVar,
	CodeRoutesCallersComputeEnvVar,
	CodeSearchComputeEnvVar,
	CodeSecuritySecretsInvestigateComputeEnvVar,
	CodeStructureInventoryComputeEnvVar,
	CodeSymbolsSearchComputeEnvVar,
	CodeTopicsInvestigateComputeEnvVar,
	CodeVisualizeComputeEnvVar,
}

// codeStoresComputeEnabled parses one code dark-lane compute flag:
// "1" or "true" (trimmed, case-insensitive) is on; anything else
// is off. It is the codeFlowComputeEnabled spelling over the
// canonical flag list, so rollback for every lane stays one
// boolean.
func codeStoresComputeEnabled(getenv func(string) string, envVar string) bool {
	return codeFlowComputeEnabled(getenv, envVar)
}

// AnyCodeStoresComputeEnabled reports whether any of the 24 code
// dark-lane compute flags is on for this process. The boot reads
// it once: OFF everywhere keeps every route on its core forward
// and opens nothing; any ON opens the shared stores runtime.
func AnyCodeStoresComputeEnabled(getenv func(string) string) bool {
	for _, envVar := range codeStoresComputeEnvVars {
		if codeStoresComputeEnabled(getenv, envVar) {
			return true
		}
	}
	return false
}

// WithCodeStoresHandler attaches h as the shared code-stores mux
// (the coreserve mounts the lane leaves build over the shared
// graph handle and content pool) and returns the server for
// chaining. Today it mounts nothing: the per-lane leaves attach
// their routes to it. A nil h is the unconfigured stores: flag-ON
// lanes answer the dest local 503 and never forward. Pass a nil
// interface, never a typed-nil handler.
func (s *Server) WithCodeStoresHandler(h http.Handler) *Server {
	s.codeStoresHandler = h
	return s
}
