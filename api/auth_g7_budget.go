// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strings"
	"time"
)

// Auth-G7 lane (eshu-hq/eshu-api#606, G6/G7 ruling section 7), owned by
// the G7a leaf and shared by G7b. The seven public login routes run under
// the same lane deadline as every auth wave (one context.WithTimeoutCause
// at the lane, AuthG2RequestBudget, cause errAuthG2Budget), so a stalled
// store still ends on the budget. What differs from the G4 write lane
// (api/auth_g4_budget.go, untouched) is which late answers pass. A login
// finishes with a redirect: the SAML ACS answers a 303 that carries the
// session and CSRF cookies, the OIDC and GitHub callbacks a 302 that does
// the same. The G4 writer passes only a late 2xx, so a late 303 would lose
// a session the library already minted. The G7 writer:
//
//   - passes a library 2xx OR 3xx first committed after expiry through
//     verbatim, status, headers (every Set-Cookie and the Location), and
//     body, filing local_ok with failure=late_commit;
//   - turns any other first commit after expiry (the library's false 401,
//     a 4xx or 5xx from a store call that hit the deadline, or no answer)
//     into 503 backend_unavailable with NO Retry-After and the fixed
//     outcome-unknown message, filing local_unknown_outcome_503 with
//     failure=outcome_unknown: an AuthnRequest or a state row may already
//     be consumed, so the caller restarts the login rather than replaying
//     the callback;
//   - never touches an answer committed before expiry.
//
// The one read route, SAML metadata (#193, a pure GET), keeps the G2 read
// lane (serveAuthLibraryLocal, api/auth_g2_budget.go): its expiry answer is
// the retryable 503, and authG7ReadRoute picks it by method and path.
//
// The check runs synchronously at the library's first commit: no
// goroutine, no mutex, no buffering, no retry. A canceled caller is not an
// expiry (context.Cause is the parent's cause), and the library answer
// passes. The writer logic is a copy of authG4WriteWriter with the pass
// rule widened; the G2 and G4 writers stay as they are.

// authG7UnknownOutcomeMessage is the fixed message of the G7
// outcome-unknown 503. It names no driver text, pool, role, or provider.
const authG7UnknownOutcomeMessage = "eshu-api: the auth login did not finish within the request budget; outcome unknown, verify before retrying"

// authG7MetadataPrefix and authG7MetadataSuffix bracket the SAML metadata
// path (d9SAMLMetadata) around its {provider_id} segment.
var authG7MetadataPrefix, authG7MetadataSuffix = func() (string, string) {
	_, path, _ := strings.Cut(d9SAMLMetadata, " ")
	prefix, suffix, _ := strings.Cut(path, "{provider_id}")
	return prefix, suffix
}()

// authG7ReadRoute reports whether r is the one G7 read route: GET on the
// SAML metadata path. Every other G7 request (SAML login and ACS, the
// OIDC and GitHub pairs) is a login write and takes the G7 writer. The
// provider segment is matched as any non-empty remainder, so an escaped
// slash in the provider id still classifies as metadata.
func authG7ReadRoute(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	rest, ok := strings.CutPrefix(r.URL.Path, authG7MetadataPrefix)
	return ok && len(rest) > len(authG7MetadataSuffix) && strings.HasSuffix(rest, authG7MetadataSuffix)
}

// serveAuthG7Login is the G7 writer lane: the same G1 local 503 legs and
// the same one deadline per request as serveAuthLibraryWrite, with the G7
// writer around the library.
func (s *Server) serveAuthG7Login(w http.ResponseWriter, r *http.Request, library http.Handler) {
	entryStart := time.Now()
	if !s.authLibraryReady(w, r, library, entryStart) {
		return
	}
	// One deadline per request, applied once here and never per store.
	ctx, cancel := context.WithTimeoutCause(r.Context(), s.authG2RequestBudget(), errAuthG2Budget)
	defer cancel()
	observed := newAuthG7Writer(w, r, ctx)
	library.ServeHTTP(observed, r.WithContext(ctx))
	if observed.status == 0 {
		// The library returned without writing: after expiry that is an
		// unknown outcome, never an implicit empty 200.
		observed.commit(0)
	}
	s.fileAuthG7Outcome(r, observed, time.Since(entryStart))
}

// authG7Writer passes every call straight through to the client writer and
// remembers the first status and whether Retry-After was set when it was
// written. It buffers nothing and changes nothing on an answer committed
// within the budget or on a late 2xx or 3xx. At a first commit after the
// budget that is neither, it answers the outcome-unknown 503 instead.
type authG7Writer struct {
	http.ResponseWriter
	r          *http.Request
	budget     context.Context
	entry      http.Header
	status     int
	retryAfter bool
	// unknown marks the outcome-unknown 503: every later library write
	// is discarded.
	unknown bool
	// late marks a 2xx or 3xx first committed after the budget expired.
	late bool
}

// newAuthG7Writer wraps w for the library call bounded by budget and
// snapshots the lane-entry headers for an outcome-unknown answer.
func newAuthG7Writer(w http.ResponseWriter, r *http.Request, budget context.Context) *authG7Writer {
	return &authG7Writer{ResponseWriter: w, r: r, budget: budget, entry: w.Header().Clone()}
}

func (w *authG7Writer) WriteHeader(status int) {
	if w.unknown {
		return
	}
	if w.status == 0 && !w.commit(status) {
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *authG7Writer) Write(b []byte) (int, error) {
	if w.unknown {
		return 0, errAuthG2Budget
	}
	if w.status == 0 && !w.commit(http.StatusOK) {
		return 0, errAuthG2Budget
	}
	return w.ResponseWriter.Write(b)
}

// authG7LatePasses reports whether a late first commit with status may
// pass: any 2xx or 3xx.
func authG7LatePasses(status int) bool { return status >= 200 && status < 400 }

// commit runs at the library's first commit with its status (0 when the
// library wrote nothing). It records the status and reports true when the
// library answer may pass; after expiry an answer outside 2xx and 3xx
// answers the outcome-unknown 503 and reports false.
func (w *authG7Writer) commit(status int) bool {
	expired := w.budget != nil && errors.Is(context.Cause(w.budget), errAuthG2Budget)
	if expired && authG7LatePasses(status) {
		w.late = true
	}
	if expired && !w.late {
		h := w.Header()
		clear(h)
		maps.Copy(h, w.entry)
		h.Del("Retry-After")
		writeBackendUnavailable(w.ResponseWriter, w.r, authG7UnknownOutcomeMessage, reasonOutcomeUnknown)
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
func (w *authG7Writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// fileAuthG7Outcome files a G7 writer answer the way fileAuthG4WriteOutcome
// files a write: a 503 that carried Retry-After is local_retryable_503, any
// other library 503 local_503, the outcome-unknown 503
// local_unknown_outcome_503 with failure=outcome_unknown, every other
// answer local_ok (failure=late_commit when the 2xx or 3xx came after
// expiry). No core answered, so the core latency stays zero. The labels
// are the G4 write lane's closed set: no new label value.
func (s *Server) fileAuthG7Outcome(r *http.Request, sw *authG7Writer, elapsed time.Duration) {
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
