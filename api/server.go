// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/credresolver"
)

// Server holds the dependencies of the dispatch surface. It answers
// health and readiness itself and proxies the authenticated /api/*
// subtree to the configured core origin (see dispatch.go). The server
// carries no credential: the key gates requests and crosses to the core
// only in the Authorization header, never in logs or health output.
// Telemetry (see telemetry.go) records per-family request, dispatch,
// authorizer, and audit-drop signals plus the structured request log.
type Server struct {
	coreBaseURL string
	apiKey      string
	core        *url.URL
	httpClient  *http.Client
	telemetry   *Telemetry
	credentials *credresolver.Resolver
	// authCompute is the SINGLE G1-G7 compute flag (see
	// api/auth_providers_compute.go). Default off: every leaf stays
	// on its legacy core-fetch path. The binary wires it from
	// ESHU_API_AUTH_COMPUTE at boot; tests toggle it directly.
	authCompute bool
	// authProviders is the PG-backed provider source behind the
	// flag-gated providers lane (see
	// api/auth_providers_compute.go). Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	authProviders coreserve.AuthProviderStore
	// authG2Library is the coreserve library mux behind the flag-gated
	// G2 session/self reads (see api/auth_g2_wave.go). Nil is the
	// unconfigured lane: flag-ON calls answer the G1 local 503 and
	// never forward.
	authG2Library http.Handler
	// authG3Library is the coreserve library mux over the admin_read
	// pool behind the flag-gated G3 admin reads (see
	// api/auth_g3_wave.go). Nil is the unconfigured lane: flag-ON calls
	// answer the G1 local 503 and never forward.
	authG3Library http.Handler
	// authG4Library is the coreserve library mux over the session_write
	// pool behind the flag-gated G4 session and token lifecycle routes
	// (see api/auth_g4_wave.go). Nil is the unconfigured lane: flag-ON
	// calls answer the G1 local 503 and never forward.
	authG4Library http.Handler
	// authG5aLibrary and authG5bLibrary are the coreserve library muxes
	// over the identity_login and identity_write pools behind the
	// flag-gated G5 credential and first-run routes (see
	// api/auth_g5_seam.go). Nil is the unconfigured lane: flag-ON calls
	// answer the G1 local 503 and never forward.
	authG5aLibrary http.Handler
	authG5bLibrary http.Handler
	// authG6aLibrary..authG6dLibrary are the coreserve library muxes over
	// the admin_write, provider_write, provider_read, and provider_probe
	// pools behind the flag-gated G6 admin identity and provider-config
	// routes (see api/auth_g6_seam.go). authG7aLibrary and authG7bLibrary
	// are the muxes over the saml_login and oauth_login pools behind the
	// flag-gated G7 login routes (see api/auth_g7_seam.go). Nil is the
	// unconfigured lane: flag-ON calls answer the G1 local 503 and never
	// forward.
	authG6aLibrary http.Handler
	authG6bLibrary http.Handler
	authG6cLibrary http.Handler
	authG6dLibrary http.Handler
	authG7aLibrary http.Handler
	authG7bLibrary http.Handler
	// authG2Budget bounds one flag-ON G2 library call (api/auth_g2_budget.go);
	// zero is the AuthG2RequestBudget default and tests shorten it.
	authG2Budget time.Duration
	// bootstrapMode is the deployment-config bootstrap_mode echo
	// the flag-ON setup-state lane answers on its 200 (see
	// api/setupstate_compute.go). Default (zero value) is empty:
	// the OFF lane never emits it, and the binary wires it from
	// BootstrapModeFromEnv at boot (compute flag ON only).
	bootstrapMode string
	// workItems is the reader-role PG source behind the promoted
	// work-items query lane (see api/admin_workitems_terminate.go).
	// Nil is the unconfigured lane: shared-key calls answer the
	// apilib local 503 and never forward.
	workItems apilibadmin.WorkItemStore
	// deadLetters is the reader-role PG source behind the promoted
	// dead-letters query lane (see api/admin_deadletters_terminate.go).
	// Nil is the unconfigured lane: shared-key calls answer the
	// apilib local 503 and never forward.
	deadLetters apilibadmin.DeadLetterStore
	// decisions is the reader-role PG source behind the promoted
	// decisions query lane (see api/admin_decisions_terminate.go).
	// Nil is the unconfigured lane: shared-key calls answer the
	// apilib local 503 and never forward.
	decisions apilibadmin.DecisionStore
	// inputInvalid is the reader-role PG source behind the promoted
	// input-invalid-facts query lane (see
	// api/admin_inputinvalid_terminate.go). Nil is the unconfigured
	// lane: shared-key calls answer the apilib local 503 and never
	// forward.
	inputInvalid apilibadmin.InputInvalidStore
	// poisonedLinks is the reader-role PG source behind the promoted
	// poisoned-links query lane (see
	// api/admin_poisonedlinks_terminate.go). Nil is the unconfigured
	// lane: shared-key calls answer the apilib local 503 and never
	// forward.
	poisonedLinks apilibadmin.PoisonedLinkStore
	// replayEvents is the reader-role PG source behind the promoted
	// replay-events query lane (see
	// api/admin_replayevents_terminate.go). Nil is the unconfigured
	// lane: shared-key calls answer the apilib local 503 and never
	// forward.
	replayEvents apilibadmin.ReplayEventStore
	// reindexProgress is the reader-role PG source behind the
	// promoted reindex-progress read lane (see
	// api/admin_reindex_progress_terminate.go). Nil is the
	// unconfigured lane: shared-key calls answer the apilib local
	// 503 and never forward.
	reindexProgress apilibadmin.MaintenanceStore
	// deltaUnionCompute is the delta-union compute flag (see
	// api/delta_union_compute.go). Default off: the route keeps its
	// core forward. The binary wires it from
	// ESHU_API_DELTA_UNION_COMPUTE at boot; tests toggle it directly.
	deltaUnionCompute bool
	// deltaUnion is the decorated completeness store behind the
	// flag-ON lane (admission, budget, observation around the apilib
	// checker). Nil is the unconfigured lane: flag-ON calls answer the
	// core-shaped 503 and never forward.
	deltaUnion apilibadmin.DeltaUnionStore
	// adminMutation is the per-operation admin mutation lane state (see
	// api/admin_mutation_lane.go): one flag and one handler per op plus
	// the shared auth-context injector. Zero value is every lane OFF:
	// the eleven mutation routes keep their write-through. The binary
	// wires it at boot; it is read-only while serving.
	adminMutation  adminMutationHost
	contentCompute contentComputeHost // content lane host (api/content_compute.go); zero value: every route OFF.
	// draining is set once by BeginDrain (see api/drain.go) and turns
	// every later /readyz into the not-ready draining verdict.
	draining atomic.Bool
	// collectorFailuresCompute is the collector-failures compute flag
	// (see api/collector_failures_compute.go). Default off: the route
	// keeps its core forward. The binary wires it from
	// ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE at boot.
	collectorFailuresCompute bool
	// collectorFailures is the observed reader-role PG store behind the
	// flag-ON lane. Nil is the unconfigured lane: flag-ON calls answer
	// the apilib not-configured 503 and never forward.
	collectorFailures apilibadmin.CollectorFailureStore
	// collectorAcksCompute is the acknowledgements-query compute flag
	// (see api/collector_acks_compute.go). Default off: the route keeps
	// its core forward. The binary wires it from
	// ESHU_API_COLLECTOR_ACKS_QUERY_COMPUTE at boot.
	collectorAcksCompute bool
	// collectorAcks is the observed reader-role PG store behind the
	// flag-ON acknowledgements lane. Nil is the unconfigured lane:
	// flag-ON calls answer the apilib not-configured 503 and never
	// forward.
	collectorAcks apilibadmin.TerminalFailureAckReader
	// supplyChainCompute is the supply-chain compute flag (see
	// api/supplychain_compute.go). Default off: the family keeps its
	// core forwards. The binary wires it from
	// ESHU_API_SUPPLY_CHAIN_COMPUTE at boot; tests toggle it directly.
	supplyChainCompute bool
	// supplyChainLibrary is the coreserve library mux behind the
	// flag-ON supply-chain lane. Nil is the unconfigured lane:
	// flag-ON calls answer the local 503 and never forward.
	supplyChainLibrary http.Handler
	// supplyChainStoreReady reports whether the attached library mux
	// was built over a probed reader pool, so the store-backed
	// routes may be handed to it (see api/supplychain_compute.go).
	// False keeps them on the local 503 while the static
	// scanner-contract route keeps serving. Default false.
	supplyChainStoreReady bool
	// supplyChainBudget bounds one flag-ON supply-chain library call
	// (see api/supplychain_compute.go). Zero is the
	// SupplyChainRequestBudget default; tests shorten it.
	supplyChainBudget time.Duration
	// supplyChainSuppressionCompute is the suppression compute flag
	// (see api/supplychain_suppression_compute.go). Default off: the
	// upsert keeps its core write-through. The binary wires it from
	// ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE at boot; tests toggle
	// it directly. It is deliberately not the read lane's flag.
	supplyChainSuppressionCompute bool
	// supplyChainSuppressionLibrary is the second, suppression-only
	// coreserve library mux behind the flag-ON lane, built over the
	// writer pool. Nil is the unconfigured lane: flag-ON calls
	// answer the local 503 and never forward.
	supplyChainSuppressionLibrary http.Handler
	// supplyChainSuppressionWriteReady reports whether the attached
	// writer mux was built over a probed writer pool, so the upsert
	// may be handed to it (see
	// api/supplychain_suppression_compute.go). False keeps the route
	// on the local 503 before the library is touched. Default false.
	supplyChainSuppressionWriteReady bool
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
	// statusCompute is the status compute flag (see
	// api/status_compute.go). Default off: the family keeps its core
	// forwards. The binary wires it from ESHU_API_STATUS_COMPUTE at
	// boot; tests toggle it directly.
	statusCompute bool
	// statusLibrary is the coreserve library mux behind the flag-ON
	// status lane. Nil is the unconfigured lane: flag-ON calls
	// answer the local 503 and never forward.
	statusLibrary http.Handler
	// statusStoreReady reports whether the attached library mux was
	// built over a probed reader pool, so store-backed routes may
	// be handed to it (see api/status_compute.go). False keeps them
	// on the local 503 while the static ingesters list keeps
	// serving. Default false.
	statusStoreReady bool
	// statusGraphReady reports whether the attached library mux was
	// built over a probed graph adapter, so graph-backed routes
	// (#287/#288, see api/status_graph_compute.go) may be handed to
	// it. False keeps them on the local 503 while the graph-free
	// status leaves keep serving. Default false.
	statusGraphReady bool
	// statusBudget bounds one flag-ON status library call (see
	// api/status_compute.go). Zero is the StatusRequestBudget
	// default; tests shorten it.
	statusBudget time.Duration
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
	// impactCompute is the impact compute flag (see
	// api/impact_compute.go). Default off: the family keeps its
	// core forwards. The binary wires it from
	// ESHU_API_IMPACT_COMPUTE at boot; tests toggle it directly.
	impactCompute bool
	// impactLibrary is the coreserve library mux behind the
	// flag-ON impact lane, built impact-specifically over the
	// graph QueryRunner. Nil is the unconfigured lane: flag-ON
	// flipped-route calls answer the local 503 and never forward.
	impactLibrary http.Handler
	// impactGraphReady reports whether the attached library mux
	// was built over an opened graph source, so the graph-only
	// pilot route may be handed to it (see api/impact_compute.go).
	// False keeps it on the local 503. Default false.
	impactGraphReady bool
	// impactDBReady reports whether the attached library mux was
	// built over a probed impact reader pool (CoreServeDeps.DB),
	// so the PG-legged flipped routes may be handed to it (see
	// api/impact_compute.go). Graph-only routes never wait on it.
	// Default false.
	impactDBReady bool
	// impactBudget bounds one flag-ON impact library call (see
	// api/impact_compute.go). Zero is the ImpactRequestBudget
	// default; tests shorten it.
	impactBudget time.Duration
	// repositoriesCompute is the repositories compute flag (see
	// api/repositories_compute.go). Default off: the family keeps
	// its core forwards. The binary wires it from
	// ESHU_API_REPOSITORIES_COMPUTE at boot; tests toggle it
	// directly.
	repositoriesCompute bool
	// repositoriesLibrary is the coreserve library mux behind the
	// flag-ON repositories lane, built repositories-specifically
	// over the graph QueryRunner and the probed repositories
	// reader pool. Nil is the unconfigured lane: flag-ON
	// flipped-route calls answer the local 503 and never forward.
	repositoriesLibrary http.Handler
	// repositoriesGraphReady reports whether the attached library
	// mux was built over an opened graph source, so the
	// graph-legged flipped routes may be handed to it (see
	// api/repositories_compute.go). False keeps them on the local
	// 503. Default false.
	repositoriesGraphReady bool
	// repositoriesDBReady reports whether the attached library mux
	// was built over a probed repositories reader pool
	// (CoreServeDeps.DB), so the PG-legged flipped routes may be
	// handed to it (see api/repositories_compute.go). Graph-only
	// routes never wait on it. Default false.
	repositoriesDBReady bool
	// repositoriesBudget bounds one flag-ON repositories library
	// call (see api/repositories_compute.go). Zero is the
	// RepositoriesRequestBudget default; tests shorten it.
	repositoriesBudget time.Duration
	packageRegistry    packageRegistryLane // compute lane, zero value off (api/package_registry_compute.go)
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
	findingsLanes               // documentation, secrets/IAM, and IaC compute state (api/findings_lanes.go)
	// metricsAppender writes the flag-ON OTEL exposition after the
	// hand-rolled series on GET /metrics (issue #513). Nil, the default
	// and the flag-OFF boot, keeps today's bytes.
	metricsAppender func(io.Writer)
}
