// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Repositories L6 story leg (epic #69, repositories wave,
// census docs/decisions/repositories-census.md L6): the
// story flip (#266). The route keeps its own wave and gate
// (api/story_wave.go, storyReadGate in api/story_terminate.go)
// and never enters the D4 picker: the flag switch below hangs
// off the story gate exactly like the L1–L5 routed switches
// hang off the D4 read gate, behind the same
// ESHU_API_REPOSITORIES_COMPUTE flag and over the same
// repositories mux (cmd/eshu-api/repositories_boot.go).
//
// Pinned handler source (internal/query/repository at the
// v0.8.0 pin, re-derived from the CURRENT pin source for
// this leaf):
//
//   - RequireContextOverview runs first (capability gate),
//     then the evidence_detail vocabulary (full default,
//     handles, unknown 400) validates before any read.
//   - The selector resolves through
//     resolveRepositoryPathSelector over h.Neo4j AND
//     h.Content (content MatchRepositories first, graph Run
//     + RunSingle fallback — with the proven refinement that
//     a canonical repo-* selector short-circuits with zero
//     store calls); WriteLookupFailure maps the outcomes
//     (unknown 404, unknown-canonical "repository not
//     found" 404, ambiguous 409).
//   - Identity reads the repository base row first
//     (Neo4j.RunSingle over repositoryBaseCypher): a graph
//     error fails to the fixed "repository story lookup
//     failed" 500, a no-row answer to the 404 — never a
//     content fallback.
//   - Coverage reads the wide RepositoryCoverage aggregate
//     (not the context's narrow port) and splits on
//     writeCoverageVerdict: a reader/graph verdict answers
//     itself (fence 503, graph verdict shape, client cancel
//     499); any other error degrades to the 200 with the
//     fixed coverage last_error vocabulary.
//   - The summary reads the content read model first
//     (scope id over ingestion_scopes, workload names from
//     the workload-identity/repository-fact join, the
//     platform materialization count, and the dependency
//     count over resolved_relationships JOIN
//     relationship_generations on the active generation);
//     when it is Available the graph counts stay silent.
//   - The graph summary runs the narrow repo-anchored reads
//     (file count, story string rows for languages,
//     workload names, and platform types at the 500+1
//     row limit with the story_rows_truncated disclosure,
//     and the dependency count); a bounded graph-read error
//     from any one narrow read fails the whole summary to
//     its fixed "repository story graph summary query
//     failed" 500.
//   - The semantic overview reads ListRepoEntities and
//     ListRepoFiles with the 5000+1 sentinel each (a fatal
//     500 on either) and shares that one bounded file list
//     with every downstream consumer.
//   - The infrastructure, deployment-artifact (candidate
//     budget 12000, 50/repo floor, related-file window
//     5000), narrative-hydration, and relationships stages
//     each degrade with their named reason instead of
//     rendering an authoritative empty; narrative hydration
//     fails to its fixed 500.
//   - Deployment evidence reads the content read model
//     first — a read-model error fails to the fixed 500,
//     never the graph — then the two bounded graph
//     directions on a cold read model.
//   - CI/CD evidence joins the file-derived static
//     workflows with the live run correlations from the
//     run-correlation store (fact_kind
//     'reducer_ci_cd_run_correlation', 20+1 page); a store
//     error fails to its fixed 500.
//   - Target documentation (DocumentationFindings with the
//     target-facts/source-only/page-state sub-reads) and
//     target support (ServiceStoryTargetSupportEvidence)
//     each fail to their fixed 500.
//   - The response builder merges limitations into the
//     answer metadata, folds the infrastructure truncation
//     into the top-level truncated field, and shapes per
//     evidence_detail before the evidence boundaries ride.
//
// Readiness therefore splits needsDB=true: the mux's DB is
// the probed repositories reader pool, so an unready graph
// OR an unready reader answers the local 503, never the
// relay. No boot change: the L0 graph wiring and the reader
// pool already feed buildRepositoriesMuxForFlag
// (cmd/eshu-api/repositories_boot.go). The catalog row flips
// independently behind ESHU_API_CATALOG_COMPUTE. Telemetry rides
// serveRepositoriesStoryLocalAs as on every sibling lane; the
// local graph and store spans come from the library's own
// QueryRunner and instrumented stores.

// serveRepositoriesStoryRouted is the #266 flag switch
// (`GET /api/v0/repositories/{repo_id}/story`, Graph + PG
// read model + run correlations + facets), hung off the
// untouched storyReadGate: flag OFF keeps the
// byte-for-byte terminated forward, flag ON serves the
// shared-key class locally. Foreign classes never reach this
// switch — the gate relays them explicitly first — and
// credential-less callers never reach it either (the
// standing 401 with zero core contact).
func (s *Server) serveRepositoriesStoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesStoryLocal(w, r)
		return
	}
	s.serveStoryTerminated(w, r)
}

// serveRepositoriesStoryLocal terminates one shared-key
// story GET locally with zero core contact, behind the
// dbReady gate (its selector, summary, read-model,
// deployment, documentation, and run-correlation legs read
// the repositories reader; readiness still requires the
// graph too, since the identity and every auxiliary panel
// are graph legs first).
func (s *Server) serveRepositoriesStoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesStoryLocalAs(w, r, true)
}

// serveRepositoriesStoryLocalAs is the testable core of the
// story local lane; allScopes is the resolved caller scope
// (always true behind the wave gate today). It mirrors
// serveRepositoriesLocalAs with needsDB=true, except the
// family authorizer judgment is the story's own
// (authorizeStorySharedKey, storyFamilyDenyMessage) — never
// the D4 deny path. The two deny branches are byte-compared
// in TestRepositoriesStoryDenyParity; a divergence there
// fails the lane even though the texts agree today. Order
// mirrors serveStoryTerminatedAs and serveRepositoriesLocalAs:
// unconfigured origin, family authorizer, then the library
// under the request budget — reached only when the boot
// reported the graph ready and the repositories reader
// ready. The dispatch outcome is filed from the answer
// actually written.
func (s *Server) serveRepositoriesStoryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeStorySharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			storyFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.repositoriesLibrary
	if library == nil || !s.repositoriesGraphReady || !s.repositoriesDBReady {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: repositories compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.repositoriesRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 instead
		// of filing local_ok on an implicit empty 200 — the
		// supply-chain lane's expiry shape, through the status
		// writer so the dispatch outcome files from the real
		// answer.
		sw.Header().Set("Retry-After", repositoriesBudgetRetryAfter)
		writeBackendUnavailable(sw, r, repositoriesBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
