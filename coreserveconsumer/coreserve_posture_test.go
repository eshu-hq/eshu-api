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

// TestPostureRoutesMountedInV0922 proves the pinned v0.9.22 coreserve mux
// on parent 527a1f832f68 mounts the replatforming posture, rogue-resources,
// security-group posture, and per-resource remediation routes (eshu#12834
// and the Wave 2 security reads), with zero outbound HTTP calls. The fixture
// mux carries no graph, so each graph-only route answers its own handler's
// graph-unavailable status, never the mux default 404.
func TestPostureRoutesMountedInV0922(t *testing.T) {
	var hits atomic.Int64
	installHTTPGuard(t, &hits)

	mux := serveFixtureMux(t, func(context.Context) error { return nil })

	for _, tc := range []struct{ target, wantDetail string }{
		{"/api/v0/replatforming/posture", "replatforming posture requires a graph backend"},
		{"/api/v0/replatforming/rogue-resources", "replatforming posture requires a graph backend"},
		{"/api/v0/security/network/security-groups", "graph backend is unavailable"},
		{"/api/v0/security/remediation/resources", "graph backend is unavailable"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
		if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
			t.Fatalf("GET %s hit mux default 404, want the mounted handler", tc.target)
		}
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), tc.wantDetail) {
			t.Fatalf("GET %s = %d %s, want 503 containing %q", tc.target, rec.Code, rec.Body.String(), tc.wantDetail)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("outbound HTTP calls = %d, want 0", got)
	}
}
