// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/authread"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/credresolver"
	"github.com/eshu-hq/eshu-api/internal/sessionstore"
)

// boot is what one process boot hands the serve owner: the handler
// chain, the api server whose readiness the drain flips, and every
// backing pool the boot opened, in the order the drain closes them
// (reverse open order).
type boot struct {
	handler http.Handler
	api     *api.Server
	pools   []poolCloser
	// authPools are the twelve auth library pools (session, audit,
	// admin_read, session_write, identity_login, identity_write,
	// admin_write, provider_write, provider_read, provider_probe,
	// saml_login, and oauth_login) the flag-ON boot opened lazily (issue
	// #512); nil with the flag off or no pool DSN. With session and audit open, the G2 library mux runs
	// on them (#514).
	authPools *authwrite.Pools
	// libraryAuth is the coreserve v0.3.0 auth wiring the flag-ON boot
	// built (issue #508); nil with the flag off. Its g2 mux, when built,
	// serves the auth-G2 routes (#514).
	libraryAuth *libraryAuth
	// adminMutation is the admin mutation lane runtime (eshu-hq/eshu-api#336)
	// when an ON lane opened its writer or audit pool; nil otherwise.
	adminMutation *adminMutationRuntime
	// deltaUnionReader is the delta-union reader runtime
	// (eshu-hq/eshu-api#169); its pool is nil unless the flag-ON lane
	// opened it. deltaUnionPerReplicaConns is its published primary-line
	// demand, set when the runtime opens the pool, for the collector
	// lane's joint check.
	deltaUnionReader          *deltaUnionReaderRuntime
	deltaUnionPerReplicaConns int
	// collectorFailureReader is the collector-failure reader runtime
	// (eshu-hq/eshu-api#322); its pool is nil unless an ON read lane
	// opened it.
	collectorFailureReader *collectorFailureReaderRuntime
	// supplyChainReader is the supply-chain reader runtime
	// (eshu-hq/eshu-api#295, #296, #310); its pool is nil unless the
	// ON supply-chain lane opened it.
	supplyChainReader *supplyChainReaderRuntime
	// supplyChainSuppressionWriter is the suppression writer
	// runtime (eshu-hq/eshu-api#443); its pool is nil unless the ON
	// suppression lane opened it.
	supplyChainSuppressionWriter *supplyChainSuppressionWriterRuntime
	// codeFlowReader is the code-flow reader runtime
	// (eshu-hq/eshu-api#383, #384); its pool is nil unless an ON
	// code-flow lane opened it.
	codeFlowReader *codeFlowReaderRuntime
	// codeStores is the shared code-stores runtime (epic #69);
	// its graph handle is nil unless an ON code lane opened it
	// and the verify passed, and its content pool is nil unless
	// an ON code lane opened it.
	codeStores *codeStoresRuntime
	// statusReader is the status reader runtime
	// (eshu-hq/eshu-api#289); its pool is nil unless the ON status
	// lane opened it.
	statusReader *statusReaderRuntime
	// impactReader is the impact reader runtime (epic #69 L5
	// head); its pool is nil unless the ON impact lane opened it.
	impactReader *impactReaderRuntime
	// repositoriesReader is the repositories reader runtime
	// (epic eshu-hq/eshu-api#69 repositories wave L0); its pool
	// is nil unless the ON repositories lane opened it.
	repositoriesReader *repositoriesReaderRuntime
	// graphRead is the shared graph-read runtime (#169, #415);
	// its source opens only when an ON lane (delta-union or
	// impact) first asks, and registers the one graph_read
	// closer then.
	graphRead *graphReadRuntime
	// statusGraph is the status graph runtime (PR5, #287/#288);
	// its own pool is nil unless the ON status lane opened it
	// (an adapter derived from the shared source owns none).
	statusGraph *statusGraphRuntime
}

// opened records one pool the boot opened. Prepending keeps pools in
// reverse open order: the last pool opened closes first.
func (b *boot) opened(name string, closeFn func(context.Context)) {
	b.pools = append([]poolCloser{{name: name, close: closeFn}}, b.pools...)
}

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
	// status reader, whose joint check sums its demand into the
	// final full-sum validation.
	codeStores := newCodeStoresRuntime(b, srv, os.Getenv, s.log)
	b.codeStores = codeStores
	if err := applyCodeStoresCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The code quality-inspect lane (#389) rides dark behind its
	// own flag. ON mounts core's quality-inspect route over the
	// shared stores' graph reader plus the shared content reader
	// (cmd/eshu-api/code_quality_inspect_boot.go).
	// It runs after the shared stores it mounts through, and
	// before the status reader, whose joint check sums the shared
	// content demand into the final full-sum validation.
	if err := applyCodeQualityInspectCompute(srv, os.Getenv, codeStores, s.log); err != nil {
		return fail(err)
	}
	// The search lane (#393) rides dark behind its own flag. ON
	// serves locally through core's search mount built over the
	// shared stores above (cmd/eshu-api/code_search_boot.go),
	// threading the optional hybrid ranker from the environment;
	// OFF keeps the core forward and opens nothing further.
	if err := applyCodeSearchCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The dead-code investigate lane (#379) rides over the shared
	// stores: ON serves locally through the investigate mount on
	// the content pool with the shared graph reader; OFF keeps
	// the core forward.
	if err := applyCodeDeadCodeInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The call-chain lane (#372) rides dark behind its own flag
	// over the shared stores above: ON mounts core's call-chain
	// route over the already-opened graph handle plus the guarded
	// content pool, or answers the dest local 503 when a piece is
	// missing. It runs before the status reader, whose joint check
	// sums its demand into the final full-sum validation.
	if err := applyCodeCallChainCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The code language-query lane (#388) rides dark behind its
	// own flag. ON mounts core's language-query route over the
	// shared stores' content reader (cmd/eshu-api/code_language_query_boot.go).
	// It runs after the shared stores it mounts through, and
	// before the status reader, whose joint check sums the shared
	// content demand into the final full-sum validation.
	if err := applyCodeLanguageQueryCompute(srv, os.Getenv, codeStores, s.log); err != nil {
		return fail(err)
	}
	// The code-topics-investigate lane (#397) rides dark behind its
	// own flag over the shared stores it mounts through
	// (cmd/eshu-api/code_topics_investigate_boot.go).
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
	// The call-chain compare lane (#373) rides dark behind its own
	// flag. ON serves locally through the pinned coreserve compare
	// mount over the already-opened graph stores above
	// (cmd/eshu-api/code_call_chain_compare_boot.go). It runs right
	// after the shared stores it mounts over, and before the status
	// reader, whose joint check sums the content pool demand.
	if err := applyCodeCallChainCompareCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The imports-investigate lane (#387) rides dark behind its own
	// flag over the shared stores above: ON mounts core's
	// imports-investigate route over the already-opened graph handle
	// plus the guarded content pool, or answers the dest local 503
	// when a piece is missing. It runs before the status reader,
	// whose joint check sums its demand into the final full-sum
	// validation.
	if err := applyCodeImportsInvestigateCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The call-graph-metrics lane (#374) rides dark behind its own
	// flag over the shared stores above: ON mounts core's
	// call-graph-metrics route over the already-opened graph handle
	// plus the guarded content pool, or answers the dest local 503
	// when a piece is missing. It runs before the status reader,
	// whose joint check sums its demand into the final full-sum
	// validation.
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
	// whose joint check sums its demand into the final full-sum
	// validation.
	if err := applyCodeRouteCallersCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The code-secrets lane (#394) rides dark behind its own
	// flag. ON mounts core's hardcoded-secrets route over the
	// shared stores' content reader
	// (cmd/eshu-api/code_secrets_boot.go). It runs after the
	// shared stores it mounts through, and before the status
	// reader, whose joint check sums the shared content demand
	// into its nine-term prefix validation; the repositories
	// lane's eleven-term check is the final full-sum validation.
	if err := applyCodeSecretsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The divergence-findings lane (#380) rides dark behind its own
	// flag over the shared stores above: ON serves findings locally
	// through core's findings mount, OFF keeps the core forward.
	if err := applyCodeDivergenceFindingsCompute(srv, os.Getenv, codeStores.source, s.log); err != nil {
		return fail(err)
	}
	// The status lane (#289 pilot) rides dark behind its own flag.
	// ON builds the coreserve library mux once — over the status
	// reader pool when its runtime probed one ready, store-free
	// otherwise — and the shared-key class serves locally
	// (cmd/eshu-api/status_boot.go,
	// cmd/eshu-api/status_reader_boot.go). It runs before the
	// impact and repositories readers, so its joint primary-line
	// check validates its nine-term prefix; the repositories
	// lane's check below is the final full-sum
	// validation.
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
	// The impact lane (L3 vehicle + #415 pilot, L5-head reader)
	// rides dark behind its own flag. ON builds the
	// impact-specific library mux over the shared graph source
	// and the impact reader pool its runtime probed ready
	// (cmd/eshu-api/impact_boot.go,
	// cmd/eshu-api/impact_reader_boot.go). It runs after the
	// status reader, whose pool it budgets with as the tenth
	// primary-line term, and before the repositories reader,
	// whose eleven-term joint check becomes the final full-sum
	// validation.
	impactReaders := newImpactReaderRuntime(b, srv, os.Getenv, s.log)
	b.impactReader = impactReaders
	if err := applyImpactCompute(srv, os.Getenv, s.apiKey, graph, impactReaders.source, supplyChains, s.log); err != nil {
		return fail(err)
	}
	// The repositories lane (repositories wave L0) rides dark
	// behind its own flag. ON builds the repositories-specific
	// library mux over the shared graph source and the
	// repositories reader pool its runtime probed ready
	// (cmd/eshu-api/repositories_boot.go,
	// cmd/eshu-api/repositories_reader_boot.go). It runs after
	// the impact reader, whose pool it budgets with as the eleventh
	// and last primary-line term, and before localAuth.
	repositoriesReaders := newRepositoriesReaderRuntime(b, srv, os.Getenv, s.log)
	b.repositoriesReader = repositoriesReaders
	if err := applyRepositoriesCompute(srv, os.Getenv, s.apiKey, graph, repositoriesReaders.source, supplyChains, s.log); err != nil {
		return fail(err)
	}
	if localAuthEnabled(os.Getenv) {
		// The session store is genuinely absent in this lane: no
		// session-pool construction has landed yet, so no
		// *sessionstore.Store can be constructed. Pass a nil
		// interface, never a typed-nil store, so cookie traffic
		// takes the nil-store relay split. The later store wiring
		// loads the secret-mapped ESHU_SESSION_DSN via
		// sessionstore.LoadCredentialFromEnv (RoleSessionRW) and
		// passes the live store here. (Unrelated: the work-items
		// reader pool above is a different store on its own DSN.)
		var sessions sessionstore.Resolver
		res := credresolver.New(s.apiKey, sessions)
		res.Enabled = true
		srv.WithCredentialResolver(res)
	}
	b.handler = srv.Handler(api.V0SunsetFromEnv(os.Getenv))
	return b, nil
}
