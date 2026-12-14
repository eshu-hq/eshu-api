// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package coreserveconsumer_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestReadModelRoutesMountedInV0920 proves the pinned v0.9.20 coreserve mux
// on parent 0b4b268b930b mounts the five migration 497 read-model routes
// (#12257/#12258/#12259) and validates their parameters before any store
// read, with zero outbound HTTP calls.
func TestReadModelRoutesMountedInV0920(t *testing.T) {
	var hits atomic.Int64
	installHTTPGuard(t, &hits)

	mux := serveFixtureMux(t, func(context.Context) error { return nil })

	for _, path := range []string{
		"/api/v0/supply-chain/sbom-components",
		"/api/v0/supply-chain/code-scanning/alerts",
		"/api/v0/supply-chain/secret-scanning/alerts",
		"/api/v0/ci-cd/runs",
		"/api/v0/ci-cd/deployments",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
			t.Fatalf("GET %s hit mux default 404, want the mounted read-model handler", path)
		}
		badRec := httptest.NewRecorder()
		mux.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, path+"?limit=0", nil))
		if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), "limit must be between 1 and 200") {
			t.Fatalf("GET %s?limit=0 = %d %s, want the read-model 400 before any store read", path, badRec.Code, badRec.Body.String())
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("outbound HTTP calls = %d, want 0", got)
	}
}

// TestGoal5RoutesMountedInV0922 proves the pinned v0.9.22 coreserve mux on
// parent dabf57564bb7 mounts the four Goal 5 Wave 3 routes (#12262/#12263/
// #12264) and validates their parameters before any store read, with zero
// outbound HTTP calls.
func TestGoal5RoutesMountedInV0922(t *testing.T) {
	var hits atomic.Int64
	installHTTPGuard(t, &hits)

	mux := serveFixtureMux(t, func(context.Context) error { return nil })

	for _, tc := range []struct {
		target   string
		wantCode int
		wantSub  string
	}{
		{"/api/v0/vault/inventory?limit=0", http.StatusBadRequest, "limit must be between 1 and 200"},
		{"/api/v0/work-items?limit=0", http.StatusBadRequest, "limit must be between 1 and 200"},
		{"/api/v0/work-items/PROJ-123", http.StatusInternalServerError, "get work item detail failed"},
		{"/api/v0/documentation/search", http.StatusBadRequest, "documentation search requires q or at least one filter"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
		if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
			t.Fatalf("GET %s hit mux default 404, want the mounted Goal 5 handler", tc.target)
		}
		if rec.Code != tc.wantCode || !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.wantSub)) {
			t.Fatalf("GET %s = %d %s, want %d containing %q", tc.target, rec.Code, rec.Body.String(), tc.wantCode, tc.wantSub)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("outbound HTTP calls = %d, want 0", got)
	}
}
