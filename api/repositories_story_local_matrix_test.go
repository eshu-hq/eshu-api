// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories L6 story local-lane matrix (epic #69, census
// docs/decisions/repositories-census.md L6): the story As
// core's vehicle-level order proof, mirroring L1
// TestRepositoriesLocalAsMatrix. The readiness/deny/serve
// legs already ride per-leaf proofs
// (TestRepositoriesL6ReadinessGates,
// TestRepositoriesStoryDenyParity,
// TestRepositoriesL6OnUsesNoDefaultClient); this matrix
// pins the two remaining vehicle legs — the unconfigured
// origin 503 and the budget-expiry retryable 503 — plus the
// story gate's foreign-relay unconfigured-origin 503, so no
// statement the L6 prod diff added stays at zero.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRepositoriesStoryLocalAsMatrix pins the story local
// lane's order: unconfigured origin, family deny (carried
// by TestRepositoriesStoryDenyParity), readiness gates
// (carried by TestRepositoriesL6ReadinessGates), library
// under budget. Vehicle-level proof only, not routed
// behavior: these legs call serveRepositoriesStoryLocalAs
// — and the story gate — directly.
func TestRepositoriesStoryLocalAsMatrix(t *testing.T) {
	t.Parallel()

	newReq := func() *http.Request {
		return authedRequest(http.MethodGet, "/api/v0/repositories/repo-current/story")
	}

	t.Run("unconfigured origin", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(library).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesStoryLocalAs(rec, newReq(), true)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") {
			t.Errorf("got %d %s, want the unconfigured-origin 503", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 0 {
			t.Errorf("library calls = %d, want 0 with no core origin", got)
		}
	})

	t.Run("budget expiry is the retryable 503", func(t *testing.T) {
		t.Parallel()
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(silentRepositoriesLibrary{}).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		srv.repositoriesBudget = repositoriesTestBudget
		rec := httptest.NewRecorder()
		srv.serveRepositoriesStoryLocalAs(rec, newReq(), true)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d %s, want the expiry 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != repositoriesBudgetRetryAfter {
			t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), repositoriesBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), "did not answer within the request budget") {
			t.Errorf("body = %s, want the fixed expiry message", rec.Body.String())
		}
	})

	t.Run("foreign relay with unconfigured origin", func(t *testing.T) {
		t.Parallel()
		srv := NewServer("", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(&countingLibrary{body: `{"local":true}`}).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		gated := srv.storyReadGate(http.HandlerFunc(srv.serveRepositoriesStoryRouted))
		req := newReq()
		req.Header.Set("Authorization", "Bearer [REDACTED]")
		rec := httptest.NewRecorder()
		gated.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") {
			t.Errorf("got %d %s, want the relay unconfigured-origin 503", rec.Code, rec.Body.String())
		}
	})
}
