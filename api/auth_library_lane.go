// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"time"
)

// serveAuthLibraryLocal is the flag-ON lane every auth wave (G2..G7)
// serves its library mux through, with zero core contact. The nil-core
// and nil-library legs answer the G1 local 503 bytes (serveProvidersLocal)
// and never run a handler. Otherwise the library writes directly to the
// client; the lane only observes the status to file the dispatch outcome
// the way the core lane does: a library 503 files local_503
// (local_retryable_503 when it carries Retry-After), every other answer
// files local_ok. The library call runs under the one lane request budget
// (api/auth_g2_budget.go); a first commit after it expired answers the
// lane's retryable 503 instead. The legacy branch of a wave seam never
// reaches this function. The auth-G4 writes take the write variant of this
// lane (serveAuthLibraryWrite, api/auth_g4_budget.go): the same legs and
// deadline, a different post-expiry answer.
func (s *Server) serveAuthLibraryLocal(w http.ResponseWriter, r *http.Request, library http.Handler) {
	entryStart := time.Now()
	if !s.authLibraryReady(w, r, library, entryStart) {
		return
	}
	// One deadline per request, applied once here and never per store.
	ctx, cancel := context.WithTimeoutCause(r.Context(), s.authG2RequestBudget(), errAuthG2Budget)
	defer cancel()
	observed := newAuthG2StatusWriter(w, r, ctx)
	s.callLocalWithPanicRecovery(observed, r, &observed.status, func() {
		library.ServeHTTP(observed, r.WithContext(ctx))
	})
	if observed.status == 0 {
		// The library returned without writing: an expired budget still
		// answers the lane 503 rather than an implicit empty 200.
		observed.answerIfExpired()
	}
	s.fileAuthG2Outcome(r, observed, time.Since(entryStart))
}

// authLibraryReady answers the G1 local 503 bytes and files local_503 when
// no core origin or no library mux is configured, and reports false; both
// library lanes call it first, so a nil mux is never served.
func (s *Server) authLibraryReady(w http.ResponseWriter, r *http.Request, library http.Handler, entryStart time.Time) bool {
	if s.coreMissingForLocal() {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return false
	}
	if library == nil {
		if s.unifiedAuth && s.unifiedAuthDeps != nil {
			allowed := false
			s.serveUnifiedGate(w, r, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				allowed = true
			}))
			if !allowed {
				return false
			}
		}
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store is not configured")
		return false
	}
	return true
}
