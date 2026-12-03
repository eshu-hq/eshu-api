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

// Shared local-compute core for the code-cypher dark lane (epic
// #69): cypher (#376) ships first; visualize (#398) reuses this
// core behind its own flag, handler, and messages when its leaf
// lands. A lane is its flag, its handler slot, and its two fixed
// messages; everything else — origin check, family authorizer,
// shared-principal injection, request budget, outcome filing — is
// this file. The shape mirrors the code-flow shared core
// (api/code_flow_local.go) the taint-path lane (#386) proved,
// with the cypher family authorizer and deny message.
//
// Satellite-side admission parity (the named risk on this lane):
// the wave gate (codeCypherReadGate) already judged the credential
// class before the terminal runs — shared-key terminates, scoped
// and OIDs bearers and session cookies relay explicitly,
// credential-less callers get the standing 401 with zero core
// contact — and this core re-checks the family authorizer exactly
// as serveCodeCypherTerminatedAs does, so the deny branch stays
// observable from dest signals and files the denied outcome on the
// native lane without dispatching.
//
// Telemetry: the lane files its dispatch outcome on the native
// lane (local_ok / local_503 / local_retryable_503 with local
// latency, core latency zero) and the shared-key authorizer
// decision, exactly as the terminated forward does; store spans
// come from internal/graphread's QueryRunner on the graph the
// boot opened, never from a core-origin call (there are none on
// this path).

// codeCypherComputeEnabled parses one code-cypher compute flag:
// "1" or "true" (trimmed, case-insensitive) is on; anything else
// is off. Rollback for every cypher lane is its one boolean.
func codeCypherComputeEnabled(getenv func(string) string, envVar string) bool {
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

// codeCypherLocalBudget bounds one local code-cypher library call
// end to end. It equals the relay dispatch timeout and stays under
// the server write timeout (45 s).
const codeCypherLocalBudget = 30 * time.Second

// codeCypherLocalBudgetRetryAfter is the Retry-After the expiry
// 503 carries.
const codeCypherLocalBudgetRetryAfter = "1"

// serveCodeCypherLocalCore is the shared testable core of every
// code-cypher local lane; allScopes is the resolved caller scope
// (always true behind the wave gate today). Order mirrors
// serveCodeCypherTerminatedAs: unconfigured origin, the family
// authorizer, then the library under the request budget on core's
// shared principal. The dispatch outcome is filed from the answer
// actually written. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// unconfiguredMessage, and a handler mounted over a literal-nil
// graph is refused at build (buildCodeCypherHandler), so it can
// never answer here.
func (s *Server) serveCodeCypherLocalCore(w http.ResponseWriter, r *http.Request, allScopes bool, handler http.Handler, budgetMessage, unconfiguredMessage string) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeCodeCypherSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			codeCypherFamilyDenyMessage)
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
	ctx, cancel := context.WithTimeout(r.Context(), codeCypherLocalBudget)
	defer cancel()
	sw := &codeCypherLocalStatusWriter{ResponseWriter: w}
	handler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeCypherLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, budgetMessage, reasonTimeout)
	}
	s.fileCodeCypherLocalOutcome(r, sw, time.Since(start))
}

// fileCodeCypherLocalOutcome files the native-lane dispatch outcome
// from the answer the lane wrote, with the local latency: a 503
// carrying Retry-After is local_retryable_503, any other 503
// local_503, and every other answer local_ok. No core answered,
// so the core latency stays zero.
func (s *Server) fileCodeCypherLocalOutcome(r *http.Request, sw *codeCypherLocalStatusWriter, elapsed time.Duration) {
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

// codeCypherLocalStatusWriter passes every call straight through
// to the client writer and remembers the first status and the
// Retry-After header the lane writes, without buffering the body,
// so the dispatch outcome files from the real answer.
type codeCypherLocalStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the status and Retry-After, then forwards.
func (w *codeCypherLocalStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *codeCypherLocalStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *codeCypherLocalStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
