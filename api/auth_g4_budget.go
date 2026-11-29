// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"time"
)

// Auth-G4 write budget (eshu-hq/eshu-api#569, G4 ruling section 7). The
// six G4 writes run under the same lane deadline as every auth wave (one
// context.WithTimeoutCause at the lane, AuthG2RequestBudget, cause
// errAuthG2Budget), so a stalled store still ends on the budget and a
// pre-commit expiry rolls the library's transaction back. What differs is
// the answer after expiry. The G2 writer (api/auth_g2_budget.go, untouched)
// replaces the first commit after expiry with a retryable 503; on a write
// that would hide a committed result: a rotate has already revoked the old
// token and the only copy of the new secret would be dropped, a session
// create would lose its Set-Cookie. The write writer instead:
//
//   - passes a library 2xx first committed after expiry through verbatim,
//     status, headers, and body, filing local_ok with failure=late_commit;
//   - turns any other first commit after expiry (the library's false 401,
//     a 4xx or 5xx from a store call that hit the deadline, or no answer)
//     into 503 backend_unavailable with NO Retry-After and the fixed
//     outcome-unknown message, filing local_unknown_outcome_503 with
//     failure=outcome_unknown. The write may or may not have committed,
//     so the caller must verify (list its tokens, read its session)
//     before retrying: a retried create mints a second row (the library
//     has no idempotency on these routes, ruling section 4);
//   - never touches an answer committed before expiry, like the G2 writer.
//
// The check runs synchronously at the library's first commit: no
// goroutine, no mutex, no buffering. A canceled caller is not an expiry
// (context.Cause is the parent's cause), and the library answer passes.

// authG4UnknownOutcomeMessage is the fixed message of the outcome-unknown
// 503. It names no driver text, pool, or role.
const authG4UnknownOutcomeMessage = "eshu-api: the auth write did not finish within the request budget; outcome unknown, verify before retrying"

// Write-lane labels: the dispatch outcome of the outcome-unknown 503 (a
// local_503 variant that never carries Retry-After, kept apart so an
// operator can tell an ambiguous write from a permanent local 503), and
// the two failure reasons the write lane files on the request log line
// (and outcome_unknown on details.reason of the 503 body).
const (
	outcomeLocalUnknown  = "local_unknown_outcome_503"
	reasonOutcomeUnknown = "outcome_unknown"
	reasonLateCommit     = "late_commit"
)

// serveAuthLibraryWrite is the write variant of serveAuthLibraryLocal
// (api/auth_library_lane.go): the same G1 local 503 legs, the same one
// deadline per request, and the write writer around the library.
func (s *Server) serveAuthLibraryWrite(w http.ResponseWriter, r *http.Request, library http.Handler) {
	entryStart := time.Now()
	if !s.authLibraryReady(w, r, library, entryStart) {
		return
	}
	// One deadline per request, applied once here and never per store.
	ctx, cancel := context.WithTimeoutCause(r.Context(), s.authG2RequestBudget(), errAuthG2Budget)
	defer cancel()
	observed := newAuthG4WriteWriter(w, r, ctx)
	library.ServeHTTP(observed, r.WithContext(ctx))
	if observed.status == 0 {
		// The library returned without writing: after expiry that is an
		// unknown outcome, never an implicit empty 200.
		observed.commit(0)
	}
	s.fileAuthG4WriteOutcome(r, observed, time.Since(entryStart))
}

// authG4WriteWriter passes every call straight through to the client
// writer and remembers the first status and whether Retry-After was set
// when it was written. It buffers nothing and changes nothing on an answer
// committed within the budget or on a late 2xx. At a first commit after
// the budget that is not a 2xx it answers the outcome-unknown 503 instead.
type authG4WriteWriter struct {
	http.ResponseWriter
	r          *http.Request
	budget     context.Context
	entry      http.Header
	status     int
	retryAfter bool
	// unknown marks the outcome-unknown 503: every later library write
	// is discarded.
	unknown bool
	// late marks a 2xx first committed after the budget expired.
	late bool
}

// newAuthG4WriteWriter wraps w for the library call bounded by budget and
// snapshots the lane-entry headers for an outcome-unknown answer.
func newAuthG4WriteWriter(w http.ResponseWriter, r *http.Request, budget context.Context) *authG4WriteWriter {
	return &authG4WriteWriter{ResponseWriter: w, r: r, budget: budget, entry: w.Header().Clone()}
}

func (w *authG4WriteWriter) WriteHeader(status int) {
	if w.unknown {
		return
	}
	if w.status == 0 && !w.commit(status) {
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *authG4WriteWriter) Write(b []byte) (int, error) {
	if w.unknown {
		return 0, errAuthG2Budget
	}
	if w.status == 0 && !w.commit(http.StatusOK) {
		return 0, errAuthG2Budget
	}
	return w.ResponseWriter.Write(b)
}

// commit runs at the library's first commit with its status (0 when the
// library wrote nothing). It records the status and reports true when the
// library answer may pass; after expiry a non-2xx answers the
// outcome-unknown 503 and reports false.
func (w *authG4WriteWriter) commit(status int) bool {
	expired := w.budget != nil && errors.Is(context.Cause(w.budget), errAuthG2Budget)
	if expired && status >= 200 && status < 300 {
		w.late = true
	}
	if expired && !w.late {
		h := w.Header()
		clear(h)
		maps.Copy(h, w.entry)
		h.Del("Retry-After")
		writeBackendUnavailable(w.ResponseWriter, w.r, authG4UnknownOutcomeMessage, reasonOutcomeUnknown)
		w.status, w.retryAfter, w.unknown = http.StatusServiceUnavailable, false, true
		return false
	}
	if status != 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	return true
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *authG4WriteWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// fileAuthG4WriteOutcome files a write-lane answer the way fileAuthG2Outcome
// files a read: a 503 that carried Retry-After is local_retryable_503, any
// other library 503 local_503, the outcome-unknown 503
// local_unknown_outcome_503 with failure=outcome_unknown, every other
// answer local_ok (failure=late_commit when the 2xx came after expiry).
// No core answered, so the core latency stays zero.
func (s *Server) fileAuthG4WriteOutcome(r *http.Request, sw *authG4WriteWriter, elapsed time.Duration) {
	outcome, retryAfter, failure := outcomeLocalOK, false, ""
	switch {
	case sw.unknown:
		outcome, failure = outcomeLocalUnknown, reasonOutcomeUnknown
	case sw.status == http.StatusServiceUnavailable && sw.retryAfter:
		outcome, retryAfter = outcomeLocalRetryable, true
	case sw.status == http.StatusServiceUnavailable:
		outcome = outcomeLocal503
	case sw.late:
		failure = reasonLateCommit
	}
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = retryAfter
		rec.failure = failure
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}
