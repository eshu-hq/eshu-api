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

// Auth-G2 request budget (eshu-hq/eshu-api#524). The coreserve library
// bounds none of the G2 store calls: its only timeout is the 500ms audit
// append. serveAuthLibraryLocal (api/auth_library_lane.go) therefore wraps
// each flag-ON library call in one deadline, AuthG2RequestBudget, applied
// once at the lane and never per store. Every wave that serves a library
// mux (G2, and G3 since eshu-hq/eshu-api#557) runs under it. The flag-OFF
// legacy lanes get the original request with no deadline.
//
// On a context error the library's cookie path answers a bare 401, a false
// denial of a valid cookie. Core has no budget, so there is no core answer
// to match; the lane authors the expiry answer itself (a recorded N1
// deviation limited to post-expiry, docs/decisions/auth-g2-census.md):
//
//   - The check runs synchronously inside authG2StatusWriter, at the
//     library's first commit. No goroutine, no mutex, no buffering.
//   - If the budget expired before that first commit, the header map goes
//     back to its lane-entry snapshot, the client gets the lane's 503
//     backend_unavailable with Retry-After and a fixed message, and every
//     later library write is discarded.
//   - Anything the library committed before expiry passes through
//     untouched, including bytes it writes after expiry.
//   - A canceled caller is not an expiry: context.Cause is then the
//     parent's cause, not errAuthG2Budget, and the library answer passes.

// AuthG2RequestBudget is the default deadline for one flag-ON G2 library
// call. It is a design default, not a measured value. It must stay below
// the 5s pool connect timeout (internal/adminwrite connectTimeout): a
// stalled handshake must end on the budget, so the lane answers the
// retryable 503 instead of the library's 401 on a connect error.
const AuthG2RequestBudget = 4 * time.Second

// authG2BudgetRetryAfter is the Retry-After the expiry 503 carries.
const authG2BudgetRetryAfter = "1"

// authG2BudgetMessage is the fixed expiry message. It names no driver
// text, pool, or role.
const authG2BudgetMessage = "eshu-api: the auth compute store did not answer within the request budget; retry"

// errAuthG2Budget is the cause the lane deadline carries, so the writer
// tells its own expiry apart from a canceled caller.
var errAuthG2Budget = errors.New("eshu-api: auth-G2 request budget exceeded")

// authG2RequestBudget is the budget this server applies: the configured
// field, or AuthG2RequestBudget when it is unset.
func (s *Server) authG2RequestBudget() time.Duration {
	if s.authG2Budget > 0 {
		return s.authG2Budget
	}
	return AuthG2RequestBudget
}

// authG2StatusWriter passes every call straight through to the client
// writer and remembers the first status and whether Retry-After was set
// when it was written. It buffers nothing and changes nothing on an
// answer the library commits within the budget. At the first commit after
// the budget expired it answers the lane's 503 instead (see above).
type authG2StatusWriter struct {
	http.ResponseWriter
	r          *http.Request
	budget     context.Context
	entry      http.Header
	status     int
	retryAfter bool
	expired    bool
}

// newAuthG2StatusWriter wraps w for the library call bounded by budget and
// snapshots the lane-entry headers for an expiry answer.
func newAuthG2StatusWriter(w http.ResponseWriter, r *http.Request, budget context.Context) *authG2StatusWriter {
	return &authG2StatusWriter{ResponseWriter: w, r: r, budget: budget, entry: w.Header().Clone()}
}

func (w *authG2StatusWriter) WriteHeader(status int) {
	if w.expired {
		return
	}
	if w.status == 0 {
		if w.answerIfExpired() {
			return
		}
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *authG2StatusWriter) Write(b []byte) (int, error) {
	if w.expired {
		return 0, errAuthG2Budget
	}
	if w.status == 0 {
		if w.answerIfExpired() {
			return 0, errAuthG2Budget
		}
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// answerIfExpired runs at the library's first commit. When the lane
// budget caused the context to end, it restores the lane-entry headers,
// writes the retryable 503, and reports true.
func (w *authG2StatusWriter) answerIfExpired() bool {
	if w.budget == nil || !errors.Is(context.Cause(w.budget), errAuthG2Budget) {
		return false
	}
	h := w.Header()
	clear(h)
	maps.Copy(h, w.entry)
	h.Set("Retry-After", authG2BudgetRetryAfter)
	writeBackendUnavailable(w.ResponseWriter, w.r, authG2BudgetMessage, reasonTimeout)
	w.status, w.retryAfter, w.expired = http.StatusServiceUnavailable, true, true
	return true
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *authG2StatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
