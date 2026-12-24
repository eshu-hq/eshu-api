// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/authread"
)

// build returns the production middleware chain over the dispatch
// routes, with the sunset date read from the environment, plus the
// pool handles it opened so the drain can close them after the last
// handler returns. A failure after a pool opened closes what was
// already opened. The request log flows through s.log, so binary
// output carries the per-request structured lines. The
// work-items, dead-letters, decisions, input-invalid-facts,
// poisoned-links, and replay-events query lanes read through the
// reader-role PG store when ESHU_API_ADMIN_READ_DSN mounts it; unset
// keeps the unconfigured lane (shared-key calls answer the local 503,
// never a forward).
func (s *server) build() (*boot, error) {
	srv := api.NewServer(s.apiKey).WithTelemetry(api.NewTelemetry(s.log))
	b := &boot{api: srv}
	fail := func(err error) (*boot, error) {
		closePools(b.closers(), poolCloseTimeout, s.log)
		return nil, err
	}
	// The mounted reader configs load first and the combined pool
	// ceiling validates before any NewStore dial: with both reader
	// pools mounted, admin + auth per-replica ceilings sum through
	// the single census source (adminread.ReaderBudget), so the two
	// separately pooled lanes stay jointly budgeted under the
	// server ceiling. A single mounted pool passes its own value
	// through its own LoadConfigFromEnv check, unchanged.
	var adminCfg *adminread.Config
	if strings.TrimSpace(os.Getenv(adminread.AdminReadDSNEnv)) != "" {
		cfg, err := adminread.LoadConfigFromEnv(os.Getenv)
		if err != nil {
			return nil, err
		}
		adminCfg = &cfg
	}
	// The G1 providers compute lane (satellite eshu-hq/eshu-api#191)
	// reads through its own reader-role PG store when
	// ESHU_API_AUTH_READ_DSN mounts it; unset keeps the unconfigured
	// lane (calls answer the local 503, never a forward).
	// The pool is separate from the admin reader pool so anonymous
	// pre-auth traffic can never borrow admin lane connections, and
	// the two stay jointly budgeted under the ceiling below.
	var authCfg *authread.Config
	if strings.TrimSpace(os.Getenv(authread.AuthReadDSNEnv)) != "" {
		cfg, err := authread.LoadConfigFromEnv(os.Getenv)
		if err != nil {
			return nil, err
		}
		authCfg = &cfg
	}
	if adminCfg != nil && authCfg != nil {
		combined := int(adminCfg.MaxConns + authCfg.MaxConns)
		if err := adminread.ReaderBudget(combined).Validate(); err != nil {
			return nil, fmt.Errorf("eshu-api: combined reader budget (admin %d + auth %d per replica): %w",
				adminCfg.MaxConns, authCfg.MaxConns, err)
		}
	}
	// The auth library pools (#512) load, budget-check, and open lazily
	// when any auth pool DSN is present; with no DSN set nothing opens.
	authPools, err := openAuthPools(os.Getenv, s.log)
	if err != nil {
		return fail(err)
	}
	if authPools != nil {
		b.authPools = authPools
		b.opened("auth_library_pools", func(context.Context) { _ = authPools.Close() })
	}
	if adminCfg != nil {
		openCtx, cancel := context.WithTimeout(context.Background(), adminReadOpenTimeout)
		defer cancel()
		store, err := s.openAdminRead(openCtx, *adminCfg)
		if err != nil {
			return fail(err)
		}
		b.opened("admin_read", func(context.Context) { store.Close() })
		srv.WithWorkItemStore(store).WithDeadLetterStore(store).WithDecisionStore(store).WithInputInvalidStore(store).WithPoisonedLinksStore(store).WithReplayEventStore(store).WithReindexProgress(store)
	}
	var authStore *authread.Store
	if authCfg != nil {
		openCtx, cancel := context.WithTimeout(context.Background(), adminReadOpenTimeout)
		defer cancel()
		opened, err := authread.NewStore(openCtx, *authCfg)
		if err != nil {
			return fail(err)
		}
		authStore = opened
		b.opened("auth_read", func(context.Context) { opened.Close() })
		srv.WithAuthProviderStore(opened)
	}
	// Builds the standalone auth library wiring unconditionally; when
	// the required auth library pools are open it mounts the auth wave
	// muxes (including auth-G2 on the G2 seam, #514).
	lib, err := applyAuthComputeWith(srv, os.Getenv, s.apiKey, authPools, s.log)
	if err != nil {
		return fail(err)
	}
	b.libraryAuth = lib
	// The providers lane lists only the login kinds G7a and G7b serve
	// (#860 item 3, auth_providers_runtime_boot.go).
	applyAuthProviderLoginRuntime(srv, authStore, lib, os.Getenv)
	if err := applyUnifiedAuthBoot(b, srv, os.Getenv, s.apiKey, lib, s.log); err != nil {
		return fail(err)
	}
	// The admin mutation lanes (#497 S3) wire unconditionally at boot,
	// running core's own handler locally over their writer and audit
	// pools when configured with core's shared auth context injected
	// (#336, cmd/eshu-api/admin_mutation_pools.go).
	if err := applyAdminMutationLanes(srv, os.Getenv, adminMutationWirers, b.adminMutationDeps(srv, os.Getenv, s.log), s.log); err != nil {
		return fail(err)
	}
	// The delta-union lane (#169 R2b) wires when its reader DSN or graph
	// URI is set and composes the dedicated delta-union reader with the
	// graph runner. It runs after the mutation lanes, whose pools it
	// budgets with, and before the collector-failure reader, which sums
	// its demand.
	delta := newDeltaUnionReaderRuntime(b, srv, os.Getenv, s.log)
	b.deltaUnionReader = delta
	// The shared graph source (graph_read_boot.go) is built once
	// here, before the first lane that can ask; it opens lazily
	// on that lane's ask and registers the one graph_read then.
	graph := newGraphReadRuntime(b, os.Getenv)
	b.graphRead = graph
	if err := applyDeltaUnionCompute(srv, os.Getenv, delta.source, graph, s.log); err != nil {
		return fail(err)
	}
	// The collector-failures (#322) and acknowledgements (#321) query
	// lanes wire when the collector-failure reader DSN is set, serving
	// through core's collector-failure reader on its own primary-pinned
	// reader pool opened once for both
	// (cmd/eshu-api/collector_failure_reader_boot.go). It runs after the
	// mutation lanes, whose pools it budgets with and whose telemetry it
	// reuses.
	readers := newCollectorFailureReaderRuntime(b, srv, os.Getenv, s.log)
	b.collectorFailureReader = readers
	if err := applyCollectorFailuresCompute(srv, os.Getenv, readers.source, s.log); err != nil {
		return fail(err)
	}
	if err := applyCollectorAcksCompute(srv, os.Getenv, readers.source, s.log); err != nil {
		return fail(err)
	}
	// The supply-chain lane (L-SCAN pilot #311; L-ADV #295/#296/#310)
	// wires unconditionally: it builds the coreserve library mux once —
	// over the supply-chain reader pool when its DSN is set and probed
	// ready, store-free otherwise — and serves locally
	// (cmd/eshu-api/supplychain_boot.go,
	// cmd/eshu-api/supplychain_reader_boot.go). It runs after the
	// collector-failure reader, whose pool it budgets with, and before
	// the suppression writer, which sums its demand.
	supplyReaders := newSupplyChainReaderRuntime(b, srv, os.Getenv, s.log)
	b.supplyChainReader = supplyReaders
	// One scoped-token chain serves the supply-chain muxes (the
	// read mux here and the suppression writer mux below) and the
	// status mux further down: the first lane that needs it builds it,
	// and later lanes reuse the identical result.
	supplyChains := &supplyChainChainSource{unified: b.unifiedAuth}
	if err := applySupplyChainComputeWithGraph(srv, os.Getenv, s.apiKey, graph, supplyReaders.source, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The suppression writer lane (L-SUPPRESS #443, P6) wires when its
	// writer DSN is set, invoked independently after the read lane —
	// never nested inside it. When configured it builds the second,
	// suppression-only library mux over the writer pool its runtime
	// probed ready (cmd/eshu-api/supplychain_suppression_boot.go,
	// cmd/eshu-api/supplychain_suppression_writer_boot.go); it runs
	// before the code-flow reader, whose joint check sums its demand.
	suppressionWriters := newSupplyChainSuppressionWriterRuntime(b, srv, os.Getenv, s.log)
	b.supplyChainSuppressionWriter = suppressionWriters
	if err := applySupplyChainSuppressionCompute(srv, os.Getenv, s.apiKey, suppressionWriters.source, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The code-flow lanes (#383 cfg-summary, #384 pdg-summary, #385
	// reaching-def, #386 taint-path) wire when the code-flow reader DSN
	// is set, serving through core's flow mounts on their shared
	// primary-pinned reader pool (cmd/eshu-api/code_flow_reader_boot.go).
	// It runs after the supply-chain lanes, whose pools it budgets with,
	// and before the status reader, which sums its demand.
	codeFlowReaders := newCodeFlowReaderRuntime(b, srv, os.Getenv, s.log)
	b.codeFlowReader = codeFlowReaders
	if err := applyCodeFlowCfgSummaryCompute(srv, os.Getenv, codeFlowReaders.source, s.log); err != nil {
		return fail(err)
	}
	if err := applyCodeFlowPdgSummaryCompute(srv, os.Getenv, codeFlowReaders.source, s.log); err != nil {
		return fail(err)
	}
	if err := applyCodeFlowReachingDefCompute(srv, os.Getenv, codeFlowReaders.source, s.log); err != nil {
		return fail(err)
	}
	if err := applyCodeFlowTaintPathCompute(srv, os.Getenv, codeFlowReaders.source, s.log); err != nil {
		return fail(err)
	}
	// The shared code stores (epic #69) wire when either the
	// code-content DSN or a Neo4j URI is set, opening the graph handle
	// and the content pool once (cmd/eshu-api/code_stores_boot.go); when
	// neither is set nothing opens and the code lanes below stay
	// unconfigured (local 503). It runs after the code-flow lanes, whose
	// pool its joint check budgets with, and before the status reader,
	// whose joint check sums its demand into its own prefix of the
	// primary line; the compare lane's check is the final full-sum
	// validation.
	codeStores := newCodeStoresRuntime(b, srv, os.Getenv, s.log)
	b.codeStores = codeStores
	if err := applyCodeStoresCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// Dead-code scan (#377) and cross-repo (#378) lanes over the shared stores.
	if err := applyCodeDeadCodeCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	if err := applyCodeDeadCodeCrossRepoCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #371 bundles lane over the shared stores.
	if err := applyCodeBundlesCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #382 divergence-report lane over the shared graph backend and content reader.
	if err := applyCodeDivergenceReportCompute(srv, os.Getenv, codeStores, s.log); err != nil {
		return fail(err)
	}
	// #389 quality-inspect lane over the shared graph and content readers.
	if err := applyCodeQualityInspectCompute(srv, os.Getenv, codeStores, s.log); err != nil {
		return fail(err)
	}
	// #393 search lane over the shared stores (threads the env hybrid ranker).
	if err := applyCodeSearchCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #379 dead-code investigate lane over the shared stores.
	if err := applyCodeDeadCodeInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #372 call-chain lane over the shared graph and content pool.
	if err := applyCodeCallChainCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #388 language-query lane over the shared content reader.
	if err := applyCodeLanguageQueryCompute(srv, os.Getenv, codeStores, s.log); err != nil {
		return fail(err)
	}
	// #397 code-topics-investigate lane over the shared stores
	// (cmd/eshu-api/code_topics_investigate_boot.go).
	if err := applyCodeTopicsInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #398 visualize lane over the shared stores graph
	// (cmd/eshu-api/code_visualize_boot.go).
	if err := applyCodeVisualizeCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #395 structure-inventory lane over the shared content pool
	// (cmd/eshu-api/code_structure_inventory_boot.go).
	if err := applyCodeStructureInventoryCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #396 symbol-search lane over the shared stores
	// (cmd/eshu-api/code_symbol_search_boot.go), threading the optional
	// hybrid ranker from the environment.
	if err := applyCodeSymbolSearchCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #376 cypher lane over the shared stores graph
	// (cmd/eshu-api/code_cypher_boot.go).
	if err := applyCodeCypherCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #390 relationships lane over the shared stores
	// (cmd/eshu-api/code_relationships_boot.go).
	if err := applyCodeRelationshipsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #391 relationship-story lane over the shared stores
	// (cmd/eshu-api/code_relationship_story_boot.go).
	if err := applyCodeRelationshipStoryCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #375 complexity lane over the shared graph and content reader.
	if err := applyCodeComplexityCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #373 call-chain compare lane over the shared stores.
	if err := applyCodeCallChainCompareCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #387 imports-investigate lane over the shared graph and content
	// pool (answers local 503 if a piece is missing).
	if err := applyCodeImportsInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #374 call-graph-metrics lane over the shared graph and content
	// pool (answers local 503 if a piece is missing).
	if err := applyCodeCallGraphMetricsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	if err := applyCodeDivergenceInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #392 routes-callers lane over the shared graph and content pool
	// (answers local 503 if a piece is missing).
	if err := applyCodeRouteCallersCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #394 secrets lane over the shared content reader (before the
	// status reader's nine-term prefix; compare's twenty-two-term check
	// is final).
	if err := applyCodeSecretsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #380 divergence-findings lane over the shared stores.
	if err := applyCodeDivergenceFindingsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The status lane (#289 pilot) wires unconditionally: it builds the
	// coreserve library mux once — over the status reader pool when its
	// DSN is set and probed ready, store-free otherwise — and serves
	// locally (cmd/eshu-api/status_boot.go,
	// cmd/eshu-api/status_reader_boot.go). It runs before the impact,
	// repositories, findings, package-registry, content, semantic search,
	// work-item evidence, service-catalog, Wave 2
	// manifest/correlations/incident, codeowners, and compare readers, so
	// its joint primary-line check validates its nine-term prefix; the
	// compare lane's check below is the final twenty-two-term full-sum
	// validation.
	// Build core's Ask wiring once before status_boot: status_boot
	// consumes NarrationPosture (#282) and applyPostWaveLanes mounts
	// Handler (#338).
	b.askBuild = buildAskOnceWith(os.Getenv, s.apiKey, s.log, s.askBuilder())
	statusReaders := newStatusReaderRuntime(b, srv, os.Getenv, s.log)
	b.statusReader = statusReaders
	// The status graph adapter (PR5) shares the already-open
	// graph pool when the delta-union lane opened it above, and
	// opens its own otherwise (cmd/eshu-api/status_graph_boot.go).
	statusGraphs := newStatusGraphRuntime(b, os.Getenv, graph.peek(), s.log)
	b.statusGraph = statusGraphs
	if err := applyStatusComputeWithAsk(srv, os.Getenv, s.apiKey, statusReaders.source, supplyChains, statusGraphs.source, b.askBuild, s.askBuilder(), s.log); err != nil {
		return fail(err)
	}
	// The D4 family lanes (impact, repositories, findings, package
	// registry) share the graph source and the scoped-token chain;
	// applyD4FamilyLanes (cmd/eshu-api/d4_lanes_boot.go) wires them in
	// that order after the status reader and before the content lane.
	if err := s.applyD4FamilyLanes(b, srv, graph, supplyChains); err != nil {
		return fail(err)
	}
	// The dependencies lane (#212) wires when the graph URI is set, over
	// the shared graph source with zero Postgres pools
	// (cmd/eshu-api/dependencies_boot.go).
	if err := applyDependenciesCompute(srv, os.Getenv, s.apiKey, graph, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The content lane (#400-#406) wires when its reader DSN is set; with
	// a valid embedder, query profile, and enforcement source it opens
	// the content reader pool, the fourteenth primary-line term
	// (fourteen-term prefix), after the package-registry reader and
	// before the semantic search, work-item evidence, service-catalog,
	// Wave 2, codeowners, and compare readers
	// (cmd/eshu-api/content_boot.go, cmd/eshu-api/content_reader_boot.go).
	b.contentReader = newContentReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyContentComputeUnified(srv, os.Getenv, s.apiKey, b.contentReader.source, contentMuxWithUnified(b.unifiedAuth), b.unifiedAuth, s.log); err != nil {
		return fail(err)
	}
	// The semantic search lane (#441) wires when its reader DSN is set
	// (15th primary-line term; cmd/eshu-api/search_boot.go,
	// cmd/eshu-api/search_reader_boot.go).
	b.searchReader = newSearchReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applySemanticSearchComputeUnified(srv, os.Getenv, s.apiKey, b.searchReader.source, searchMuxWithUnified(b.unifiedAuth), b.unifiedAuth, s.log); err != nil {
		return fail(err)
	}
	// The graph-entities lane (#229) wires when the graph URI is set
	// (cmd/eshu-api/graph_entities_boot.go): Neo4j-only over the shared
	// graph source (zero PG, zero poolbudget delta).
	if err := applyGraphEntitiesCompute(srv, os.Getenv, s.apiKey, graph, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The work-items evidence (#313) and service-catalog (#276) lanes
	// wire when their reader DSNs are set (16th and 17th primary-line
	// terms).
	b.workItemReader = newWorkItemReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyWorkItemEvidenceCompute(srv, os.Getenv, s.apiKey, b.workItemReader.source, supplyChains, workItemMuxWithUnified(b.unifiedAuth), s.log); err != nil {
		return fail(err)
	}
	b.serviceCatalogReader = newServiceCatalogReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyServiceCatalogCompute(srv, os.Getenv, s.apiKey, b.serviceCatalogReader.source, supplyChains, serviceCatalogMuxWithUnified(b.unifiedAuth), s.log); err != nil {
		return fail(err)
	}
	// Pre-construct the strictly lazy services reader runtime before
	// applyWaveComputeLanes so Wave 2 lanes (such as workloads) can reuse
	// b.servicesReader, while applyServicesCompute reuses the same
	// memoized runtime later in applyPostWaveLanes.
	b.servicesReader = newServicesReaderRuntime(b, srv, os.Getenv, s.log)
	// The Wave 2 route lanes (#268, #440, #244, #246, #233, #245, #431)
	// wire unconditionally at boot. Missing dependencies or no leaf wirer
	// leave the handler nil and fail-closed at the seam (local 503, zero
	// core calls); leaves register via registerWaveLaneWirer without
	// editing boot.go (cmd/eshu-api/wave_lanes_boot.go).
	if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
		Boot:         b,
		Server:       srv,
		Getenv:       os.Getenv,
		APIKey:       s.apiKey,
		Graph:        graph,
		SupplyChains: supplyChains,
		Log:          s.log,
	}); err != nil {
		return fail(err)
	}
	// Post-Wave-2 lanes (G2 pure, service-report, capabilities, ask,
	// codeowners, compare, services, and Wave 5) live in wave5_boot.go.
	askDeferred, err := s.applyPostWaveLanes(b, srv, graph, supplyChains)
	if err != nil {
		return fail(err)
	}
	b.handler = srv.Handler(api.V0SunsetFromEnv(os.Getenv))
	if askDeferred != nil {
		askDeferred.set(b.handler)
	}
	return b, nil
}
