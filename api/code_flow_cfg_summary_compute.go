// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Code-flow cfg-summary flag-gated local compute (satellite
// eshu-hq/eshu-api#383, epic #69): the dark pilot of the code-flow
// census (docs/decisions/code-flow-census.md). The route keeps its
// W6a wave entry (api/code_flow_wave.go) and the registerCodeFlowWave
// loop; only the terminal behind the untouched wave gate changes,
// through codeFlowWaveTerminal (api/code_flow_wave_terminal.go),
// and only for cfg-summary — pdg-summary, reaching-def, and
// taint-path keep their core forwards.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeFlowTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally: the pinned coreserve cfg-summary mount
// (MountCodeFlowCfgSummary over NewCodeFlowReader, built by
// cmd/eshu-api/code_flow_reader_boot.go) answers in-process with
// zero core-origin HTTP calls. Byte parity comes from running core
// code: this lane owns no SQL, no handler bytes, and no fixed
// messages; eshu-api supplies only the least-privilege pool
// (internal/codeflowread) to core's reader constructor. ON never
// falls back to core (ADR-0002 binary ownership): a missing
// handler answers the dest local 503, and a handler mounted over a
// literal-nil reader answers core's own store-unavailable 503.
//
// The request reaches the library with core's shared principal
// injected (ContextWithSharedAuthContext, the admin-mutation seam):
// the wave gate already judged the shared key, which core maps to
// AllScopes, so the handler's grant check sees exactly the
// principal a forwarded call carries today. Foreign credential
// classes still relay explicitly through codeFlowReadGate, exactly
// as on every sibling lane; the census claim covers the shared-key
// class only.
//
// Named divergences, each pinned by a test and recorded in the
// census: only canonical repository ids resolve (Neo4j/Content
// are nil in the pilot deps, so a name/slug selector answers
// core's 400 where prod answers 200); the slash twin gets the
// library mux's 404, as core's own mux answers it; the 30 s budget
// answers the retryable 503 when the library returns without
// writing after expiry.

// CodeFlowCfgSummaryComputeEnvVar is the cfg-summary compute flag.
// Read once at boot by cmd/eshu-api; unset or any other value keeps
// the route on its core forward. "1" or "true" (trimmed,
// case-insensitive) switches the shared-key class to local
// computation. Rollback is this one boolean.
const CodeFlowCfgSummaryComputeEnvVar = "ESHU_API_CODE_FLOW_CFG_SUMMARY_COMPUTE"

// codeFlowCfgSummaryPath is the route path the W6a wave carries
// for the pilot.
const codeFlowCfgSummaryPath = "/api/v0/code/flow/cfg-summary"

// CodeFlowCfgSummaryRequestBudget bounds one local cfg-summary
// library call end to end. It equals the relay dispatch timeout
// and stays under the server write timeout (45 s).
const CodeFlowCfgSummaryRequestBudget = 30 * time.Second

// codeFlowCfgSummaryBudgetRetryAfter is the Retry-After the expiry
// 503 carries.
const codeFlowCfgSummaryBudgetRetryAfter = "1"

// codeFlowCfgSummaryBudgetMessage is the fixed expiry message. It
// names no store, driver, or role.
const codeFlowCfgSummaryBudgetMessage = "eshu-api: the code-flow cfg-summary compute library did not answer within the request budget; retry"

// CodeFlowCfgSummaryComputeEnabled reports whether the cfg-summary
// compute flag is on for this process. Default off.
func CodeFlowCfgSummaryComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(CodeFlowCfgSummaryComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithCodeFlowCfgSummaryCompute switches the cfg-summary compute
// flag on this server and returns the server for chaining. Default
// (zero value) is off: the core forward, byte for byte.
func (s *Server) WithCodeFlowCfgSummaryCompute(on bool) *Server {
	s.codeFlowCfgSummaryCompute = on
	return s
}

// WithCodeFlowCfgSummaryHandler attaches h as the flag-ON local
// handler (the coreserve cfg-summary mount the boot built) and
// returns the server for chaining. A nil h is the unconfigured
// lane: flag-ON calls answer the dest local 503 and never
// forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeFlowCfgSummaryHandler(h http.Handler) *Server {
	s.codeFlowCfgSummaryHandler = h
	return s
}

// serveCodeFlowCfgSummaryRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the
// ON lane core-free while the OFF lane keeps its documented
// forward.
func (s *Server) serveCodeFlowCfgSummaryRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeFlowCfgSummaryCompute {
		s.serveCodeFlowCfgSummaryLocal(w, r)
		return
	}
	s.serveCodeFlowTerminated(w, r)
}

// serveCodeFlowCfgSummaryLocal terminates one shared-key
// cfg-summary POST locally with zero core contact.
func (s *Server) serveCodeFlowCfgSummaryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeFlowCfgSummaryLocalAs(w, r, true)
}

// serveCodeFlowCfgSummaryLocalAs is the testable core of the local
// lane; allScopes is the resolved caller scope (always true behind
// the wave gate today). Order mirrors serveCodeFlowTerminatedAs:
// unconfigured origin, the family authorizer, then the library
// under the request budget on core's shared principal. The
// dispatch outcome is filed from the answer actually written.
func (s *Server) serveCodeFlowCfgSummaryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeCodeFlowSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			codeFlowFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	handler := s.codeFlowCfgSummaryHandler
	if handler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: code-flow cfg-summary compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeFlowCfgSummaryRequestBudget)
	defer cancel()
	sw := &codeFlowCfgSummaryStatusWriter{ResponseWriter: w}
	handler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowCfgSummaryBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeFlowCfgSummaryBudgetMessage, reasonTimeout)
	}
	s.fileCodeFlowCfgSummaryOutcome(r, sw, time.Since(start))
}

// fileCodeFlowCfgSummaryOutcome files the native-lane dispatch
// outcome from the answer the lane wrote, with the local latency:
// a 503 carrying Retry-After is local_retryable_503, any other 503
// local_503, and every other answer local_ok. No core answered,
// so the core latency stays zero.
func (s *Server) fileCodeFlowCfgSummaryOutcome(r *http.Request, sw *codeFlowCfgSummaryStatusWriter, elapsed time.Duration) {
	outcome, retryAfter := outcomeLocalOK, false
	if sw.status == http.StatusServiceUnavailable {
		outcome = outcomeLocal503
		if sw.retryAfter {
			outcome, retryAfter = outcomeLocalRetryable, true
		}
	}
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = retryAfter
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}

// codeFlowCfgSummaryStatusWriter passes every call straight
// through to the client writer and remembers the first status and
// the Retry-After header the lane writes, without buffering the
// body, so the dispatch outcome files from the real answer.
type codeFlowCfgSummaryStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the status and Retry-After, then forwards.
func (w *codeFlowCfgSummaryStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *codeFlowCfgSummaryStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *codeFlowCfgSummaryStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
