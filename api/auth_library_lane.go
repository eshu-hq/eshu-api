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
// reaches this function.
func (s *Server) serveAuthLibraryLocal(w http.ResponseWriter, r *http.Request, library http.Handler) {
	entryStart := time.Now()
	if s.core == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	if library == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store is not configured")
		return
	}
	// One deadline per request, applied once here and never per store.
	ctx, cancel := context.WithTimeoutCause(r.Context(), s.authG2RequestBudget(), errAuthG2Budget)
	defer cancel()
	observed := newAuthG2StatusWriter(w, r, ctx)
	library.ServeHTTP(observed, r.WithContext(ctx))
	if observed.status == 0 {
		// The library returned without writing: an expired budget still
		// answers the lane 503 rather than an implicit empty 200.
		observed.answerIfExpired()
	}
	s.fileAuthG2Outcome(r, observed, time.Since(entryStart))
}
