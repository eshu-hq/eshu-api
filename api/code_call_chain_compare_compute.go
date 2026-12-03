// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-graph call-chain compare flag-gated local compute (satellite
// eshu-hq/eshu-api#373): the second lane of the code-graph census.
// The route keeps its G-a wave entry (api/code_graph_wave.go) and
// the untouched wave gate; only the terminal behind that gate
// changes, through a wave-terminal selector the shared graph family
// file will add, and only for compare.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeGraphTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared local-serve shape the code-flow lanes
// proved (api/code_flow_local.go): the pinned coreserve compare
// mount (MountCodeCallChainCompare over the already-opened graph
// stores, built by cmd/eshu-api over the shared graph handle plus
// the guarded content pool) answers in-process with zero
// core-origin HTTP calls. Byte parity comes from running core
// code: this lane owns no SQL and no handler bytes.
//
// Nil posture differs from the flow lanes on purpose: compare has
// no upstream nil-graph guard, so a nil Neo4j must never be
// dispatched into a mount. codeCallChainCompareHandler returns nil
// for a nil reader, leaving the lane handler nil so flag-ON calls
// answer the dest local 503 — never a forward, never a mount over
// nil. Content nil mounts degraded (selector-only): canonical
// repository ids resolve without a store while aliases stay
// refused.
//
// Profile divergence from the call-chain lane (#372), pinned by
// tests: compare mounts at local_authoritative, not production.
// The compare capability (call_graph.compare_code_paths) requires
// authoritative graph mode, so a production mount answers the
// capability 501 where the dark lane must serve. Zero Profile
// defaults to production in the mount and is wrong for this lane.
//
// Named divergences are the flow pilot's, pinned by tests: only
// canonical repository ids resolve (Content is nil, so a name/slug
// selector answers core's 400 where prod answers 200); the slash
// twin gets the library mux's 404, as core's own mux answers it;
// the 30 s budget answers the retryable 503 when the library
// returns without writing after expiry.

// CodeCallChainCompareComputeEnvVar is the call-chain compare
// compute flag. Read once at boot by cmd/eshu-api; unset or any
// other value keeps the route on its core forward. "1" or "true"
// (trimmed, case-insensitive) switches the shared-key class to
// local computation. Rollback is this one boolean.
const CodeCallChainCompareComputeEnvVar = "ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPARE_COMPUTE"

// codeCallChainComparePath is the route path the G-a wave carries
// for this lane. The api tests spell the same path; the wave table
// is the frozen source.
const codeCallChainComparePath = "/api/v0/code/call-chain/compare"

// CodeCallChainCompareRequestBudget bounds one local compare
// library call end to end; it is the shared code-flow local budget
// (api/code_flow_local.go).
const CodeCallChainCompareRequestBudget = codeFlowLocalBudget

// codeCallChainCompareBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeCallChainCompareBudgetMessage = "eshu-api: the code-graph call-chain compare compute library did not answer within the request budget; retry"

// codeCallChainCompareUnconfiguredMessage is the fixed message for
// the flag-ON unconfigured lane. It names no store, driver, or
// role.
const codeCallChainCompareUnconfiguredMessage = "eshu-api: code-graph call-chain compare compute is not configured"

// CodeCallChainCompareComputeEnabled reports whether the compare
// compute flag is on for this process. Default off.
func CodeCallChainCompareComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeCallChainCompareComputeEnvVar)
}

// WithCodeCallChainCompareCompute switches the compare compute flag
// on this server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithCodeCallChainCompareCompute(on bool) *Server {
	s.codeCallChainCompareCompute = on
	return s
}

// WithCodeCallChainCompareHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the
// already-opened graph stores) and returns the server for chaining.
// A nil h is the unconfigured lane: flag-ON calls answer the dest
// local 503 and never forward. Pass a nil interface, never a
// typed-nil handler.
func (s *Server) WithCodeCallChainCompareHandler(h http.Handler) *Server {
	s.codeCallChainCompareHandler = h
	return s
}

// codeCallChainCompareHandler builds the flag-ON local handler over
// the already-opened stores: backend selects the graph adapter
// while deps carries the opened Neo4j and content readers plus the
// compare profile. A nil Neo4j reader refuses the build and returns
// nil — compare has no upstream nil-graph guard, so the reader must
// never be dispatched into a mount. A nil mux error likewise
// returns nil. The boot attaches a non-nil result through
// WithCodeCallChainCompareHandler and leaves the lane unconfigured
// otherwise.
func codeCallChainCompareHandler(backend coreserve.GraphBackend, deps coreserve.CodeGraphDeps) http.Handler {
	deps.GraphBackend = backend
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeCallChainCompare(mux, deps); err != nil {
		return nil
	}
	return mux
}

// serveCodeCallChainCompareRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two branches
// stay textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveCodeCallChainCompareRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeCallChainCompareCompute {
		s.serveCodeCallChainCompareLocal(w, r)
		return
	}
	s.serveCodeGraphTerminated(w, r)
}

// serveCodeCallChainCompareLocal terminates one shared-key compare
// POST locally with zero core contact.
func (s *Server) serveCodeCallChainCompareLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeCallChainCompareLocalAs(w, r, true)
}

// serveCodeCallChainCompareLocalAs is the compare spelling of the
// shared local-serve shape (api/code_flow_local.go): unconfigured
// origin, the code-graph family authorizer, then the mounted
// library under the request budget on core's shared principal. Kept
// as the test seam the deny branch drives. It duplicates the
// family-neutral core with the graph authorizer and deny message
// swapped in; the flag parse, budget const, status writer, and
// outcome filing stay shared.
func (s *Server) serveCodeCallChainCompareLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeCodeGraphSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			codeGraphFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	if s.codeCallChainCompareHandler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			codeCallChainCompareUnconfiguredMessage)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeCallChainCompareRequestBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	s.codeCallChainCompareHandler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeCallChainCompareBudgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}
