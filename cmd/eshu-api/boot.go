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
// output carries the per-request structured lines. The N3 credential
// front rides dark unless ESHU_LOCAL_AUTH switches it on. The
// work-items, dead-letters, decisions, input-invalid-facts,
// poisoned-links, and replay-events query lanes read through the
// reader-role PG store when ESHU_API_ADMIN_READ_DSN mounts it; unset
// keeps the unconfigured lane (shared-key calls answer the local 503,
// never a forward).
func (s *server) build() (*boot, error) {
	srv := api.NewServer(s.coreBaseURL, s.apiKey).WithTelemetry(api.NewTelemetry(s.log))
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
	// lane (flag-ON calls answer the local 503, never a forward).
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
	// with the compute flag on; flag off reads nothing else.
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
	if authCfg != nil {
		openCtx, cancel := context.WithTimeout(context.Background(), adminReadOpenTimeout)
		defer cancel()
		authStore, err := authread.NewStore(openCtx, *authCfg)
		if err != nil {
			return fail(err)
		}
		b.opened("auth_read", func(context.Context) { authStore.Close() })
		srv.WithAuthProviderStore(authStore)
	}
	// With both auth library pools open, the flag-ON step also mounts
	// the auth-G2 library mux on the G2 seam (#514).
	lib, err := applyAuthComputeWith(srv, os.Getenv, s.apiKey, authPools, s.log)
	if err != nil {
		return fail(err)
	}
	b.libraryAuth = lib
	// The admin mutation lanes (#497 S3) ride dark behind one flag per
	// operation. ON lanes run core's own handler locally over their
	// writer and audit pools with core's shared auth context injected
	// (#336, cmd/eshu-api/admin_mutation_pools.go).
	if err := applyAdminMutationLanes(srv, os.Getenv, adminMutationWirers, b.adminMutationDeps(srv, os.Getenv, s.log), s.log); err != nil {
		return fail(err)
	}
	// The delta-union lane (#169 R2b) rides dark behind its own flag
	// and composes the dedicated delta-union reader with the graph
	// runner. It runs after the mutation lanes, whose pools it budgets
	// with, and before the collector-failure reader, which sums its
	// demand.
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
	// The collector-failures (#322) and acknowledgements (#321) query lanes
	// ride dark behind their own flags. ON lanes serve through core's
	// collector-failure reader on its own primary-pinned reader pool,
	// opened once for both and only when a flag is on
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
	// rides dark behind its own flag. ON builds the coreserve library
	// mux once — over the supply-chain reader pool when its runtime
	// probed one ready, store-free otherwise — and the shared-key
	// class serves locally (cmd/eshu-api/supplychain_boot.go,
	// cmd/eshu-api/supplychain_reader_boot.go). It runs after the
	// collector-failure reader, whose pool it budgets with, and
	// before the suppression writer, which sums its demand.
	supplyReaders := newSupplyChainReaderRuntime(b, srv, os.Getenv, s.log)
	b.supplyChainReader = supplyReaders
	// One scoped-token chain serves the supply-chain muxes (the
	// read mux here and the suppression writer mux below) and the
	// status mux further down: the first ON lane builds it, the
	// later lanes reuse the identical result.
	supplyChains := &supplyChainChainSource{}
	if err := applySupplyChainComputeChained(srv, os.Getenv, s.apiKey, supplyReaders.source, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The suppression writer lane (L-SUPPRESS #443, P6) rides dark
	// behind its own flag, invoked unconditionally after the read
	// lane — never nested inside it. ON builds the second,
	// suppression-only library mux over the writer pool its
	// runtime probed ready (cmd/eshu-api/supplychain_suppression_boot.go,
	// cmd/eshu-api/supplychain_suppression_writer_boot.go); it runs
	// before the code-flow reader, whose joint check sums its
	// demand.
	suppressionWriters := newSupplyChainSuppressionWriterRuntime(b, srv, os.Getenv, s.log)
	b.supplyChainSuppressionWriter = suppressionWriters
	if err := applySupplyChainSuppressionCompute(srv, os.Getenv, s.apiKey, suppressionWriters.source, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The code-flow lanes (#383 cfg-summary, #384 pdg-summary, #385 reaching-def, #386 taint-path) ride
	// dark behind their own flags. ON serves through core's flow mounts on their
	// shared primary-pinned reader pool (cmd/eshu-api/code_flow_reader_boot.go).
	// It runs after the supply-chain lanes, whose pools it budgets
	// with, and before the status reader, which sums its demand.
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
	// The shared code stores (epic #69) ride dark behind the 24
	// code dark-lane flags. Any ON opens the graph handle and the
	// content pool once (cmd/eshu-api/code_stores_boot.go); OFF
	// everywhere opens nothing. It runs after the code-flow lanes,
	// whose pool its joint check budgets with, and before the
	// status reader, whose joint check sums its demand into its
	// own prefix of the primary line; the compare lane's check is
	// the final full-sum validation.
	codeStores := newCodeStoresRuntime(b, srv, os.Getenv, s.log)
	b.codeStores = codeStores
	if err := applyCodeStoresCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// Dead-code scan (#377) and cross-repo (#378) lanes: local serve when ON, core forward when OFF.
	if err := applyCodeDeadCodeCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	if err := applyCodeDeadCodeCrossRepoCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #371 bundles lane (dark): ON serves locally, OFF keeps the core forward.
	if err := applyCodeBundlesCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #382 divergence-report lane (dark): ON mounts core's route over the
	// shared graph backend + content reader; runs after shared stores.
	if err := applyCodeDivergenceReportCompute(srv, os.Getenv, codeStores, s.log); err != nil {
		return fail(err)
	}
	// #389 quality-inspect lane (dark): ON mounts core's route over the
	// shared graph + content readers; runs after shared stores, before
	// the status reader whose joint check sums content demand.
	if err := applyCodeQualityInspectCompute(srv, os.Getenv, codeStores, s.log); err != nil {
		return fail(err)
	}
	// #393 search lane (dark): ON serves locally via core's mount over the
	// shared stores (threads the env hybrid ranker); OFF keeps the core forward.
	if err := applyCodeSearchCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// Dead-code investigate lane (#379): local serve when ON, core forward when OFF.
	if err := applyCodeDeadCodeInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #372 call-chain lane (dark): ON mounts core's route over the
	// shared graph + content pool; runs before the status reader.
	if err := applyCodeCallChainCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #388 language-query lane (dark): ON mounts core's route over the
	// shared content reader; runs after shared stores, before status reader.
	if err := applyCodeLanguageQueryCompute(srv, os.Getenv, codeStores, s.log); err != nil {
		return fail(err)
	}
	// The code-topics-investigate lane (#397) rides dark behind its own flag
	// over the shared stores (cmd/eshu-api/code_topics_investigate_boot.go).
	if err := applyCodeTopicsInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The visualize lane (#398) rides dark behind its own flag. ON
	// serves through core's visualize mount on the shared stores
	// graph opened above (cmd/eshu-api/code_visualize_boot.go).
	if err := applyCodeVisualizeCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The structure-inventory lane (#395) rides dark behind its own
	// flag over the shared stores above
	// (cmd/eshu-api/code_structure_inventory_boot.go): OFF keeps
	// the core forward; ON serves locally through core mount on
	// the content pool. It runs right after the stores it mounts
	// over, and before the status reader.
	if err := applyCodeStructureInventoryCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The symbol-search lane (#396) rides dark behind its own
	// flag. ON serves locally through core's symbol-search mount
	// built over the shared stores above
	// (cmd/eshu-api/code_symbol_search_boot.go), threading the
	// optional hybrid ranker from the environment; OFF keeps the
	// core forward and opens nothing further.
	if err := applyCodeSymbolSearchCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The cypher lane (#376) rides dark behind its own flag. ON serves
	// through core's cypher mount on the shared stores graph opened
	// above (cmd/eshu-api/code_cypher_boot.go).
	if err := applyCodeCypherCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The relationships lane (#390) rides dark behind its own flag. ON
	// serves locally through core's relationships mount built over the
	// shared stores above (cmd/eshu-api/code_relationships_boot.go); OFF
	// keeps the core forward and opens nothing further.
	if err := applyCodeRelationshipsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The relationship-story lane (#391) rides dark behind its own
	// flag. ON serves locally through core's relationship-story
	// mount built over the shared stores above
	// (cmd/eshu-api/code_relationship_story_boot.go); OFF keeps the
	// core forward and opens nothing further.
	if err := applyCodeRelationshipStoryCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #375 complexity lane (dark): ON serves via core's mount over the
	// shared graph + content reader; OFF keeps the core forward.
	if err := applyCodeComplexityCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #373 call-chain compare lane (dark): ON serves locally via the
	// pinned compare mount; runs after shared stores, before status.
	if err := applyCodeCallChainCompareCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The imports-investigate lane (#387) rides dark behind its own
	// flag over the shared stores above: ON mounts core's
	// imports-investigate route over the already-opened graph handle
	// plus the guarded content pool, or answers the dest local 503
	// when a piece is missing. It runs before the status reader,
	// whose joint check sums its demand into its own prefix of the
	// primary line.
	if err := applyCodeImportsInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The call-graph-metrics lane (#374) rides dark behind its own
	// flag over the shared stores above: ON mounts core's
	// call-graph-metrics route over the already-opened graph handle
	// plus the guarded content pool, or answers the dest local 503
	// when a piece is missing. It runs before the status reader,
	// whose joint check sums its demand into its own prefix of the
	// primary line.
	if err := applyCodeCallGraphMetricsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	if err := applyCodeDivergenceInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The routes-callers lane (#392) rides dark behind its own
	// flag over the shared stores above: ON mounts core's
	// routes-callers route over the already-opened graph handle
	// plus the guarded content pool, or answers the dest local 503
	// when a piece is missing. It runs before the status reader,
	// whose joint check sums its demand into its own prefix of the
	// primary line.
	if err := applyCodeRouteCallersCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #394 secrets lane (dark): ON mounts core's hardcoded-secrets route over the
	// shared content reader; runs after shared stores, before the status reader
	// (nine-term prefix; the compare lane's twenty-two-term check is final).
	if err := applyCodeSecretsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// #380 divergence-findings lane (dark): ON serves findings locally; OFF keeps the core forward.
	if err := applyCodeDivergenceFindingsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The status lane (#289 pilot) rides dark behind its own flag.
	// ON builds the coreserve library mux once — over the status
	// reader pool when its runtime probed one ready, store-free
	// otherwise — and the shared-key class serves locally
	// (cmd/eshu-api/status_boot.go,
	// cmd/eshu-api/status_reader_boot.go). It runs before the
	// impact, repositories, findings, package-registry, content,
	// semantic search, work-item evidence, service-catalog, Wave 2
	// manifest/correlations/incident, codeowners, and compare readers, so
	// its joint primary-line check validates its nine-term prefix; the
	// compare lane's check below is the final twenty-two-term
	// full-sum validation.
	statusReaders := newStatusReaderRuntime(b, srv, os.Getenv, s.log)
	b.statusReader = statusReaders
	// The status graph adapter (PR5) shares the already-open
	// graph pool when the delta-union lane opened it above, and
	// opens its own otherwise (cmd/eshu-api/status_graph_boot.go).
	statusGraphs := newStatusGraphRuntime(b, os.Getenv, graph.peek(), s.log)
	b.statusGraph = statusGraphs
	if err := applyStatusComputeChained(srv, os.Getenv, s.apiKey, statusReaders.source, supplyChains, statusGraphs.source, s.log); err != nil {
		return fail(err)
	}
	// The D4 family lanes (impact, repositories, findings, package
	// registry) share the graph source and the scoped-token chain;
	// applyD4FamilyLanes (cmd/eshu-api/d4_lanes_boot.go) wires them in
	// that order after the status reader and before the content lane.
	if err := s.applyD4FamilyLanes(b, srv, graph, supplyChains); err != nil {
		return fail(err)
	}
	// The dependencies lane (#212) rides dark behind its own flag over
	// the shared graph source with zero Postgres pools
	// (cmd/eshu-api/dependencies_boot.go).
	if err := applyDependenciesCompute(srv, os.Getenv, s.apiKey, graph, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The content lane (#400-#406) rides dark behind seven flags; any
	// ON wires the lane, and with a valid embedder and query profile, a
	// shared key and a set DSN it opens the content reader pool, the
	// fourteenth primary-line term (fourteen-term prefix), after the
	// package-registry reader and before the semantic search, work-item
	// evidence, service-catalog, Wave 2, codeowners, and compare readers
	// (cmd/eshu-api/content_boot.go, cmd/eshu-api/content_reader_boot.go).
	b.contentReader = newContentReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyContentCompute(srv, os.Getenv, s.apiKey, b.contentReader.source, buildContentMux, s.log); err != nil {
		return fail(err)
	}
	// The semantic search lane (#441) rides dark behind
	// ESHU_API_SEMANTIC_SEARCH_COMPUTE; ON wires the lane, and with a
	// valid embedder and query profile, a shared key, no
	// provider-profiles block, and a set DSN it opens the search reader
	// pool, the fifteenth primary-line term (validating the fifteen-term
	// prefix), after the content reader (cmd/eshu-api/search_boot.go,
	// cmd/eshu-api/search_reader_boot.go) and before the work-items
	// reader (sixteenth term), service-catalog reader (seventeenth term),
	// Wave 2's manifest (eighteenth), correlations (nineteenth), and
	// incident (twentieth) readers via reservePrimaryLinePool, codeowners
	// (twenty-first), and compare (twenty-second and final term).
	b.searchReader = newSearchReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applySemanticSearchCompute(srv, os.Getenv, s.apiKey, b.searchReader.source, buildSearchMux, s.log); err != nil {
		return fail(err)
	}
	// The graph-entities lane (#229) rides dark behind its own flag
	// (cmd/eshu-api/graph_entities_boot.go): Neo4j-only over the shared
	// graph source (zero PG, zero poolbudget delta).
	if err := applyGraphEntitiesCompute(srv, os.Getenv, s.apiKey, graph, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The work-items evidence (#313) and service-catalog (#276) lanes ride
	// dark behind their own flags; ON opens their dedicated reader pools
	// as the sixteenth and seventeenth primary-line terms (validating the
	// sixteen-term and seventeen-term prefixes) before Wave 2's manifest
	// (eighteenth), correlations (nineteenth), and incident (twentieth)
	// readers via reservePrimaryLinePool, the codeowners reader
	// (twenty-first), and the compare reader (twenty-second and final).
	b.workItemReader = newWorkItemReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyWorkItemEvidenceCompute(srv, os.Getenv, s.apiKey, b.workItemReader.source, supplyChains, buildWorkItemMuxForFlag, s.log); err != nil {
		return fail(err)
	}
	b.serviceCatalogReader = newServiceCatalogReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyServiceCatalogCompute(srv, os.Getenv, s.apiKey, b.serviceCatalogReader.source, supplyChains, buildServiceCatalogMuxForFlag, s.log); err != nil {
		return fail(err)
	}
	// The Wave 2 route lanes (#268, #440, #244, #246, #233, #245, #431)
	// ride dark behind per-route flags. ON with no leaf wirer leaves the
	// handler nil and fail-closed at the seam (local 503, zero core
	// calls); leaves register via registerWaveLaneWirer without editing
	// boot.go (cmd/eshu-api/wave_lanes_boot.go).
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
	if err := applyG2PureComputeWith(b, srv, os.Getenv, s.apiKey, s.log); err != nil {
		return fail(err)
	}
	if err := applyServiceReportComputeWith(b, srv, os.Getenv, s.apiKey, s.log); err != nil {
		return fail(err)
	}
	// The capabilities lane (#197) rides dark behind its own flag. ON
	// builds the store-free coreserve library mux over the shared
	// scoped-token chain (zero PG, zero Neo4j, zero poolbudget cost).
	if err := applyCapabilitiesCompute(srv, os.Getenv, s.apiKey, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The Ask lane (#338) rides dark behind ESHU_API_ASK_COMPUTE with a
	// deferred in-process handler bound to b.handler below (zero pools).
	askDeferred := applyAskCompute(srv, os.Getenv, s.apiKey, s.log)
	// The codeowners lane (#205, Option 3A) rides dark behind
	// ESHU_API_CODEOWNERS_COMPUTE. ON builds the codeowners library mux
	// only when both the shared graph source and the probed codeowners
	// reader pool are ready; it runs after applyWaveComputeLanes so its
	// reader pool is the twenty-first primary-line term (ahead of the
	// twenty-second and final compare reader term; cmd/eshu-api/codeowners_boot.go,
	// cmd/eshu-api/codeowners_reader_boot.go).
	b.codeownersReader = newCodeownersReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyCodeownersCompute(srv, os.Getenv, s.apiKey, graph, b.codeownersReader.source, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The compare lane (#399, Option A) rides dark behind
	// ESHU_API_COMPARE_COMPUTE (22nd term); the services lane
	// (#277/#278/#279/#281) rides dark behind ESHU_API_SERVICES_COMPUTE
	// as the 23rd and final primary-line term.
	b.compareReader = newCompareReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyCompareCompute(srv, os.Getenv, s.apiKey, graph, b.compareReader.source, supplyChains, s.log); err != nil {
		return fail(err)
	}
	b.servicesReader = newServicesReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyServicesCompute(srv, os.Getenv, s.apiKey, graph, b.servicesReader.source, s.log); err != nil {
		return fail(err)
	}
	if res := localAuthResolver(os.Getenv, s.apiKey); res != nil {
		srv.WithCredentialResolver(res)
	}
	b.handler = srv.Handler(api.V0SunsetFromEnv(os.Getenv))
	if askDeferred != nil {
		askDeferred.set(b.handler)
	}
	return b, nil
}
