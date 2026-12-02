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

// Shared local-compute core for the code-flow dark lanes (epic
// #69): cfg-summary (#383) shipped first as the pilot; pdg-summary
// (#384) extracted this core so every flow route serves through one
// implementation behind the untouched W6a wave gate. A lane is its
// flag, its handler slot, and its two fixed messages; everything
// else — origin check, family authorizer, shared-principal
// injection, request budget, outcome filing — is this file.
//
// Telemetry: the lane files its dispatch outcome on the native
// lane (local_ok / local_503 / local_retryable_503 with local
// latency, core latency zero) and the shared-key authorizer
// decision, exactly as the cfg pilot did; store-query spans come
// from internal/codeflowread's connector on the reader pool the
// boot built. An operator finds a dark-lane failure from the
// dispatch outcome series plus the postgresql/read spans, never
// from a core-origin call (there are none on this path).

// codeFlowComputeEnabled parses one code-flow compute flag:
// "1" or "true" (trimmed, case-insensitive) is on; anything else
// is off. Rollback for every lane is its one boolean.
func codeFlowComputeEnabled(getenv func(string) string, envVar string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(envVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// codeFlowLocalBudget bounds one local code-flow library call end
// to end. It equals the relay dispatch timeout and stays under
// the server write timeout (45 s).
const codeFlowLocalBudget = 30 * time.Second

// codeFlowLocalBudgetRetryAfter is the Retry-After the expiry 503
// carries.
const codeFlowLocalBudgetRetryAfter = "1"

// serveCodeFlowLocalAs is the shared testable core of every
// code-flow local lane; allScopes is the resolved caller scope
// (always true behind the wave gate today). Order mirrors
// serveCodeFlowTerminatedAs: unconfigured origin, the family
// authorizer, then the library under the request budget on core's
// shared principal. The dispatch outcome is filed from the answer
// actually written. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// unconfiguredMessage, and a handler mounted over a literal-nil
// reader answers core's own store-unavailable 503.
func (s *Server) serveCodeFlowLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, handler http.Handler, budgetMessage, unconfiguredMessage string) {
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
	if handler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			unconfiguredMessage)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), codeFlowLocalBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	handler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, budgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}

// fileCodeFlowLocalOutcome files the native-lane dispatch outcome
// from the answer the lane wrote, with the local latency: a 503
// carrying Retry-After is local_retryable_503, any other 503
// local_503, and every other answer local_ok. No core answered,
// so the core latency stays zero.
func (s *Server) fileCodeFlowLocalOutcome(r *http.Request, sw *codeFlowLocalStatusWriter, elapsed time.Duration) {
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

// codeFlowLocalStatusWriter passes every call straight through to
// the client writer and remembers the first status and the
// Retry-After header the lane writes, without buffering the body,
// so the dispatch outcome files from the real answer.
type codeFlowLocalStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the status and Retry-After, then forwards.
func (w *codeFlowLocalStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *codeFlowLocalStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *codeFlowLocalStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
