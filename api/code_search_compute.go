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

// Code-search flag-gated local compute (satellite
// eshu-hq/eshu-api#393, epic #69): the search lane of the code
// section, on the pattern the code-flow pilot (#383) proved and the
// taint-path lane (#386) extended. The route keeps its W4 wave entry
// (api/code_search_wave.go) and the registerCodeSearchWave loop;
// only the terminal behind the untouched wave gate changes, through
// codeSearchWaveTerminal, and only for /code/search —
// /code/symbols/search (#396) stays on serveCodeSearchTerminated.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeSearchTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared local-serve mechanics
// (api/code_flow_local.go): the pinned coreserve search mount
// (MountCodeSearch over NewCodeContentReader, built by the shared
// code-stores base over the same least-privilege content pool and
// grant manifest as the other code lanes) answers in-process with
// zero core-origin HTTP calls. Byte parity comes from running core
// code: this lane owns no SQL and no handler bytes.
//
// Unlike the cfg/pdg flow lanes, the search lane threads an
// optional hybrid ranker: buildCodeSearchHandler takes the
// coreserve.NewCodeHybridRankerFromEnv(getenv) result as a param
// (nil when semantic search is unset = lexical parity) and boot
// supplies it later. The symbol route never consults the ranker.
//
// Named divergences are the flow pilot's, pinned by tests and
// recorded in the census: only canonical repository ids resolve
// (Neo4j is nil in the lane deps, so a name/slug selector answers
// core's own 400 not-found where prod answers 200); the slash
// twin gets the library mux's 404, as core's own mux answers it;
// the 30 s budget answers the retryable 503 when the library
// returns without writing after expiry.
//
// With nil Neo4j the repo-scoped content rows ride core's own
// nil-graph fallback, so they carry the graph source label and the
// authoritative-graph truth basis — core's own bytes for these
// deps, byte-pinned by the lane tests, not a satellite invention.

// CodeSearchComputeEnvVar lives with the other 23 code dark-lane
// flag literals in api/code_stores_compute.go (epic #69 canonical
// list); this lane references that literal and owns only its
// setters, handler builder, and terminals below. Read once at boot
// by cmd/eshu-api; unset or any other value keeps the route on its
// core forward. "1" or "true" (trimmed, case-insensitive) switches
// the shared-key class to local computation. Rollback is this one
// boolean.

// codeSearchPath is the route path the W4 wave carries for this
// lane. The api tests spell the same path; the wave table is the
// frozen source.
const codeSearchPath = "/api/v0/code/search"

// CodeSearchRequestBudget bounds one local search library call end
// to end; it is the shared local-serve budget
// (api/code_flow_local.go).
const CodeSearchRequestBudget = codeFlowLocalBudget

// codeSearchBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const codeSearchBudgetMessage = "eshu-api: the code search compute library did not answer within the request budget; retry"

// CodeSearchComputeEnabled reports whether the search compute flag
// is on for this process. Default off.
func CodeSearchComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeSearchComputeEnvVar)
}

// WithCodeSearchCompute switches the search compute flag on this
// server and returns the server for chaining. Default (zero value)
// is off: the core forward, byte for byte.
func (s *Server) WithCodeSearchCompute(on bool) *Server {
	s.codeSearchCompute = on
	return s
}

// WithCodeSearchHandler attaches h as the flag-ON local handler
// (the coreserve search mount the boot builds over the content
// reader pool) and returns the server for chaining. A nil h is the
// unconfigured lane: flag-ON calls answer the dest local 503 and
// never forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeSearchHandler(h http.Handler) *Server {
	s.codeSearchHandler = h
	return s
}

// codeSearchRanker is the structural ranker interface the handler
// builder accepts. Its method set is identical to core's internal
// codemodel.CodeResultReranker, which the satellite cannot import,
// so the coreserve.NewCodeHybridRankerFromEnv(getenv) result (nil
// when semantic search is unset) satisfies it directly. A nil
// ranker serves the lexical content order unchanged, exactly as
// core does when the ranker is unset.
type codeSearchRanker interface {
	Rerank(ctx context.Context, repoID, query string, results []map[string]any) ([]map[string]any, bool)
}

// buildCodeSearchHandler mounts core's search route over core's
// content reader on the already-opened content pool db, threading
// the ranker (nil for lexical order). It opens no drivers and no
// pools: the shared code-stores base owns the pool, the probe, and
// the grant manifest. A nil db refuses the mount and returns no
// handler — unlike the flow reader, core's content reader
// constructor answers a literal nil for a nil pool and the search
// handler would dereference it, so the lane stays on the dest
// local 503 instead of serving a panic.
func buildCodeSearchHandler(contentDB *sql.DB, ranker codeSearchRanker) (http.Handler, error) {
	if contentDB == nil {
		return nil, nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeSearch(mux, coreserve.CodeSearchDeps{
		Content:      coreserve.NewCodeContentReader(contentDB, nil),
		HybridRanker: ranker,
	}); err != nil {
		return nil, fmt.Errorf("mount code search: %w", err)
	}
	return mux, nil
}

// serveCodeSearchRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two branches
// stay textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveCodeSearchRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeSearchCompute {
		s.serveCodeSearchLocal(w, r)
		return
	}
	s.serveCodeSearchTerminated(w, r)
}

// serveCodeSearchLocal terminates one shared-key search POST
// locally with zero core contact.
func (s *Server) serveCodeSearchLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeSearchLocalAs(w, r, true)
}

// serveCodeSearchLocalAs is the search spelling of the shared
// local-serve core (api/code_flow_local.go), kept as the test seam
// the deny branch drives. Order mirrors
// serveCodeSearchTerminatedAs: unconfigured origin, the family
// authorizer, then the library under the request budget on core's
// shared principal. The dispatch outcome is filed from the answer
// actually written. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// the search unconfigured message.
func (s *Server) serveCodeSearchLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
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
	if s.codeSearchHandler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: code search compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeSearchRequestBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	s.codeSearchHandler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeSearchBudgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}

// codeSearchWaveTerminal picks the terminal behind the W4 wave gate
// for one codeSearchWave entry: /code/search (#393) takes its flag
// switch, so the OFF lane keeps its documented forward and the ON
// lane serves locally; /code/symbols/search (#396, a different
// leaf) stays on serveCodeSearchTerminated unconditionally.
func (s *Server) codeSearchWaveTerminal(entry codeSearchRoute) http.HandlerFunc {
	if entry.Path == codeSearchPath {
		return s.serveCodeSearchRouted
	}
	return s.serveCodeSearchTerminated
}
