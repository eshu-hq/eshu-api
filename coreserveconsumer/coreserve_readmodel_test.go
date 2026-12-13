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
