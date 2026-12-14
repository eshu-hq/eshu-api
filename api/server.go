// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Server holds the dependencies of the standalone API surface. It
// answers health and readiness itself and routes the authenticated
// /api/* subtree to wired local compute lanes (or fails closed locally
// with 503 when a lane is unconfigured, see dispatch.go). The server
// carries no credential at rest and maintains no outbound HTTP relay to
// any core origin.
// Telemetry (see telemetry.go) records per-family request, dispatch,
// authorizer, and audit-drop signals plus the structured request log.
type Server struct {
	apiKey    string
	telemetry *Telemetry
	// unifiedAuth enables P5 unified auth over local credential resolvers.
	unifiedAuth     bool
	unifiedAuthDeps *coreserve.CoreServeDeps
	localReadyCheck func(context.Context) error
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
	// authDefaultTenantID is the raw ESHU_DEFAULT_TENANT_ID value the
	// providers lane resolves an empty tenant_id against (see
	// api/auth_providers_default_tenant.go). Blank means "default".
	authDefaultTenantID string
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
	// setupTokenConfigured selects the setup_token claim_mode on the
	// flag-ON setup-state lane (see setupstate_claim_mode.go).
	setupTokenConfigured bool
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
	// terminated local 503. The binary wires it from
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
	// draining, set once by BeginDrain (api/drain.go), makes every later /readyz not-ready draining.
	draining atomic.Bool
	// collectorFailuresCompute is the collector-failures compute flag
	// (see api/collector_failures_compute.go). Default off: the route
	// keeps its terminated local 503. The binary wires it from
	// ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE at boot.
	collectorFailuresCompute bool
	// collectorFailures is the observed reader-role PG store behind the
	// flag-ON lane. Nil is the unconfigured lane: flag-ON calls answer
	// the apilib not-configured 503 and never forward.
	collectorFailures apilibadmin.CollectorFailureStore
	// collectorAcksCompute is the acknowledgements-query compute flag
	// (see api/collector_acks_compute.go). Default off: the route keeps
	// its terminated local 503. The binary wires it from
	// ESHU_API_COLLECTOR_ACKS_QUERY_COMPUTE at boot.
	collectorAcksCompute bool
	// collectorAcks is the observed reader-role PG store behind the
	// flag-ON acknowledgements lane. Nil is the unconfigured lane:
	// flag-ON calls answer the apilib not-configured 503 and never
	// forward.
	collectorAcks apilibadmin.TerminalFailureAckReader
	// supplyChainCompute is the supply-chain compute flag (see
	// api/supplychain_compute.go). Default off: the family keeps its
	// terminated local 503. The binary wires it from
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
	// statusCompute is the status compute flag (see
	// api/status_compute.go). Default off: the family keeps its
	// terminated local 503. The binary wires it from ESHU_API_STATUS_COMPUTE at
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
	// impactCompute is the impact compute flag (see
	// api/impact_compute.go). Default off: the family keeps its
	// terminated local 503. The binary wires it from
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
	impactBudget                 time.Duration
	repositoriesLane                                                     // repositories and catalog compute state (api/repositories_compute.go)
	packageRegistry              packageRegistryLane                     // compute lane, zero value off (api/package_registry_compute.go)
	codeComputeLanes                                                     // code-flow and code-stores compute state (api/code_lanes.go)
	findingsLanes                                                        // documentation, secrets/IAM, and IaC compute state (api/findings_lanes.go)
	capabilities                 capabilitiesLane                        // capabilities compute lane, zero value off (api/capabilities_compute.go)
	ask                          askLane                                 // ask compute lane, zero value off (api/ask_compute.go)
	graphEntities                graphEntitiesLane                       // graph-entities compute lane (api/graph_entities_compute.go); zero value off.
	codeowners                   codeownersLane                          // codeowners compute lane, zero value off (api/codeowners_compute.go)
	compare                      compareLane                             // compare compute lane, zero value off (api/compare_compute.go)
	services                     servicesLane                            // services compute lane, zero value off (api/services_compute.go)
	cicd                         cicdLane                                // CI/CD compute lane, zero value off (api/cicd_compute.go)
	serviceIntelligenceReport    serviceIntelligenceReportLane           // #280 service intelligence report compute lane (api/service_intelligence_compute.go); zero value: OFF.
	freshness                    freshnessLane                           // freshness compute lane, zero value off (api/freshness_compute.go)
	entities                     entitiesLane                            // entities compute lane, zero value off (api/entities_compute.go)
	componentExtensions          componentExtensionsLane                 // component-extensions compute lane, zero value off (api/component_extensions_compute.go)
	replatforming                replatformingLane                       // replatforming compute lane, zero value off (api/replatforming_compute.go)
	ecosystem                    ecosystemLane                           // ecosystem compute lane, zero value off (api/ecosystem_compute.go)
	waveCompute                  waveComputeHost                         // Wave 2 flag-gated local compute lanes (api/wave_compute_lanes.go); zero value: every lane OFF.
	g2Compute                    g2PureComputeHost                       // Storeless G2 local compute lanes (api/g2_compute.go); zero value: both lanes OFF.
	collectorExtractionReadiness collectorExtractionReadinessComputeHost // Storeless collector-extraction-readiness compute lane (api/collector_extraction_readiness_compute.go); zero value: OFF.
	serviceReport                serviceReportComputeHost                // Storeless service-report compose compute lane (api/service_report_compute.go); zero value: OFF.
	dependencies                 dependenciesLane                        // dependencies compute lane, zero value off (api/dependencies_compute.go)
	semanticSearch               semanticSearchComputeHost               // #441 semantic search local compute state (api/semantic_search_compute.go); zero value: OFF.
	w8bPGLanes                                                           // work-item evidence (#313) and service-catalog (#276) compute state (api/w8b_pg_compute.go)
	// metricsAppender writes the flag-ON OTEL exposition after the
	// hand-rolled series on GET /metrics (issue #513). Nil, the default
	// and the flag-OFF boot, keeps today's bytes.
	metricsAppender func(io.Writer)
}
