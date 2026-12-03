// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-symbol-search flag-gated local compute (satellite
// eshu-hq/eshu-api#396, epic #69): the symbol-search lane of the
// code section, on the pattern the code-flow pilot (#383) proved,
// the taint-path lane (#386) extended, and the search lane (#393)
// mirrored. The route keeps its W4 wave entry
// (api/code_search_wave.go) and the registerCodeSearchWave loop;
// only the terminal behind the untouched wave gate changes, through
// codeSearchWaveTerminal, and only for /code/symbols/search —
// /code/search (#393, a different leaf) stays on
// serveCodeSearchTerminated.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeSearchTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared local-serve mechanics
// (api/code_flow_local.go): the pinned coreserve symbol-search
// mount (MountCodeSymbolSearch over NewCodeContentReader, built by
// the shared code-stores base over the same least-privilege content
// pool and grant manifest as the other code lanes) answers
// in-process with zero core-origin HTTP calls. Byte parity comes
// from running core code: this lane owns no SQL and no handler
// bytes.
//
// Unlike the cfg/pdg flow lanes, the search family threads an
// optional hybrid ranker: buildCodeSymbolSearchHandler takes the
// coreserve.NewCodeHybridRankerFromEnv(getenv) result as a param
// (nil when semantic search is unset = lexical parity) and boot
// supplies it later. The symbol route never consults the ranker.
// (The mount threads it; the handler ignores it —
// coreserve/code_search.go documents the same. A non-nil ranker
// therefore serves byte-identical answers on this lane; the proof
// test pins both legs against the direct mount.)
//
// Named divergences are the flow pilot's, pinned by tests:
// only canonical repository ids resolve (Neo4j is nil in the lane
// deps, so a name/slug selector answers core's own 400 not-found
// where prod answers 200); the slash twin gets the library mux's
// 404, as core's own mux answers it; the 30 s budget answers the
// retryable 503 when the library returns without writing after
// expiry.
//
// With nil Neo4j the repo-scoped symbol rows ride core's own
// content-store symbol-aware path, so they carry the content-store
// source backend and the content-index truth basis — core's own
// bytes for these deps, byte-pinned by the lane tests, not a
// satellite invention.

// CodeSymbolSearchComputeEnvVar is the symbol-search compute
// flag. Read once at boot by cmd/eshu-api; unset or any other
// value keeps the route on its core forward. "1" or "true"
// (trimmed, case-insensitive) switches the shared-key class to
// local computation. Rollback is this one boolean.
const CodeSymbolSearchComputeEnvVar = "ESHU_API_CODE_SYMBOL_SEARCH_COMPUTE"

// codeSymbolSearchPath is the route path the W4 wave carries for
// this lane. The api tests spell the same path; the wave table is
// the frozen source.
const codeSymbolSearchPath = "/api/v0/code/symbols/search"

// CodeSymbolSearchRequestBudget bounds one local symbol-search
// library call end to end; it is the shared local-serve budget
// (api/code_flow_local.go).
const CodeSymbolSearchRequestBudget = codeFlowLocalBudget

// codeSymbolSearchBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeSymbolSearchBudgetMessage = "eshu-api: the code symbol-search compute library did not answer within the request budget; retry"

// CodeSymbolSearchComputeEnabled reports whether the
// symbol-search compute flag is on for this process. Default off.
func CodeSymbolSearchComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeSymbolSearchComputeEnvVar)
}

// WithCodeSymbolSearchCompute switches the symbol-search compute
// flag on this server and returns the server for chaining. Default
// (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCodeSymbolSearchCompute(on bool) *Server {
	s.codeSymbolSearchCompute = on
	return s
}

// WithCodeSymbolSearchHandler attaches h as the flag-ON local
// handler (the coreserve symbol-search mount the boot builds over
// the content reader pool) and returns the server for chaining. A
// nil h is the unconfigured lane: flag-ON calls answer the dest
// local 503 and never forward. Pass a nil interface, never a
// typed-nil handler.
func (s *Server) WithCodeSymbolSearchHandler(h http.Handler) *Server {
	s.codeSymbolSearchHandler = h
	return s
}

// codeSymbolSearchRanker is the structural ranker interface the
// handler builder accepts. Its method set is identical to core's
// internal codemodel.CodeResultReranker, which the satellite
// cannot import, so the
// coreserve.NewCodeHybridRankerFromEnv(getenv) result (nil when
// semantic search is unset) satisfies it directly. The symbol
// route never consults it: a nil ranker serves the lexical content
// order unchanged, exactly as core does when the ranker is unset,
// and a non-nil ranker answers byte-identically (pinned by the
// builder-threads-deps proof).
type codeSymbolSearchRanker interface {
	Rerank(ctx context.Context, repoID, query string, results []map[string]any) ([]map[string]any, bool)
}

// buildCodeSymbolSearchHandler mounts core's symbol-search route
// over core's content reader on the already-opened content pool
// db, threading the ranker (never consulted on this route). It
// opens no drivers and no pools: the shared code-stores base owns
// the pool, the probe, and the grant manifest. A nil db refuses
// the mount and returns no handler — unlike the flow reader,
// core's content reader constructor answers a literal nil for a
// nil pool and the symbol-search handler would dereference it, so
// the lane stays on the dest local 503 instead of serving a panic.
func buildCodeSymbolSearchHandler(contentDB *sql.DB, ranker codeSymbolSearchRanker) (http.Handler, error) {
	if contentDB == nil {
		return nil, nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeSymbolSearch(mux, coreserve.CodeSearchDeps{
		Content:      coreserve.NewCodeContentReader(contentDB, nil),
		HybridRanker: ranker,
	}); err != nil {
		return nil, fmt.Errorf("mount code symbol search: %w", err)
	}
	return mux, nil
}

// serveCodeSymbolSearchRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the
// ON lane core-free while the OFF lane keeps its documented
// forward.
func (s *Server) serveCodeSymbolSearchRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeSymbolSearchCompute {
		s.serveCodeSymbolSearchLocal(w, r)
		return
	}
	s.serveCodeSearchTerminated(w, r)
}

// serveCodeSymbolSearchLocal terminates one shared-key
// symbol-search POST locally with zero core contact.
func (s *Server) serveCodeSymbolSearchLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeSymbolSearchLocalAs(w, r, true)
}

// serveCodeSymbolSearchLocalAs is the symbol-search spelling of
// the shared local-serve core (api/code_flow_local.go), kept as
// the test seam the deny branch drives. Order mirrors
// serveCodeSearchTerminatedAs: unconfigured origin, the family
// authorizer, then the library under the request budget on core's
// shared principal. The dispatch outcome is filed from the answer
// actually written. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// the symbol-search unconfigured message.
func (s *Server) serveCodeSymbolSearchLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeCodeSearchSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			codeSearchFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	if s.codeSymbolSearchHandler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: code symbol-search compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeSymbolSearchRequestBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	s.codeSymbolSearchHandler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeSymbolSearchBudgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}

// codeSearchWaveTerminal picks the terminal behind the W4 wave gate
// for one codeSearchWave entry: /code/symbols/search (#396) takes
// its flag switch, so the OFF lane keeps its documented forward
// and the ON lane serves locally; /code/search (#393, a different
// leaf) stays on serveCodeSearchTerminated unconditionally.
func (s *Server) codeSearchWaveTerminal(entry codeSearchRoute) http.HandlerFunc {
	if entry.Path == codeSymbolSearchPath {
		return s.serveCodeSymbolSearchRouted
	}
	return s.serveCodeSearchTerminated
}
