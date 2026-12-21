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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestWave3SecurityAndSSMRoutesMountedInV0920 proves the pinned v0.9.20
// coreserve mux on parent 764a2ee1976d mounts all seven Wave 3 routes
// (#12458/#12514) with zero outbound HTTP calls.
func TestWave3SecurityAndSSMRoutesMountedInV0920(t *testing.T) {
	var hits atomic.Int64
	installHTTPGuard(t, &hits)

	mux := serveFixtureMux(t, func(context.Context) error { return nil })

	for _, path := range []string{
		"/api/v0/cloud/ssm-host-inventory/summary",
		"/api/v0/security/compute-posture/summary",
		"/api/v0/security/compute-posture",
		"/api/v0/security/remediation/progress",
		"/api/v0/security/trusted-advisor/checks/summary",
		"/api/v0/security/trusted-advisor/checks",
		"/api/v0/security/trusted-advisor/resources",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == http.StatusNotFound {
			t.Fatalf("GET %s = 404, want mounted Wave 3 handler (body %s)", path, rec.Body.String())
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("outbound HTTP calls = %d, want 0", got)
	}
}

// TestWorkingContextRouteMountedInV0920 proves the pinned v0.9.20 coreserve
// mux on parent 0b4b268b930b mounts GET /api/v0/repositories/{repo_id}/working-context
// (#12645/#12672) with zero outbound HTTP calls.
func TestWorkingContextRouteMountedInV0920(t *testing.T) {
	var hits atomic.Int64
	installHTTPGuard(t, &hits)

	mux := serveFixtureMux(t, func(context.Context) error { return nil })

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repository:r_12345678/working-context", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
		t.Fatalf("GET working-context hit mux default 404, want mounted working-context handler")
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("outbound HTTP calls = %d, want 0", got)
	}
}

// TestEcosystemDependencyGraphRouteMountedInV0920 proves the pinned v0.9.20
// coreserve mux on parent 0b4b268b930b mounts
// GET /api/v0/ecosystem/dependency-graph (#12675/#12685/#12697/#12711) and
// enforces Wave C parameter validation with zero outbound HTTP calls.
func TestEcosystemDependencyGraphRouteMountedInV0920(t *testing.T) {
	var hits atomic.Int64
	installHTTPGuard(t, &hits)

	mux := serveFixtureMux(t, func(context.Context) error { return nil })

	req := httptest.NewRequest(http.MethodGet, "/api/v0/ecosystem/dependency-graph", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
		t.Fatalf("GET ecosystem/dependency-graph hit mux default 404, want mounted dependency-graph handler")
	}
	// Wave C parameter validation runs before graph access, proving the bumped
	// parent is live inside the v0.9.22 coreserve consumer build.
	badReq := httptest.NewRequest(http.MethodGet, "/api/v0/ecosystem/dependency-graph?verbs=NOT_A_VERB", nil)
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("GET ecosystem/dependency-graph?verbs=NOT_A_VERB = %d %s, want 400", badRec.Code, badRec.Body.String())
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("outbound HTTP calls = %d, want 0", got)
	}
}

// TestNVDBaselineTripCloseMountedInV0926 proves the pinned v0.9.26
// coreserve package exports AdminMutationNVDBaselineTripClose as the
// thirteenth admin mutation operation and mounts
// POST /api/v0/admin/nvd-baseline-trip/close with zero outbound HTTP calls.
func TestNVDBaselineTripCloseMountedInV0926(t *testing.T) {
	var hits atomic.Int64
	installHTTPGuard(t, &hits)

	ops := coreserve.AdminMutationOperations()
	if len(ops) != 13 || ops[12].ID != coreserve.AdminMutationNVDBaselineTripClose {
		t.Fatalf("AdminMutationOperations = %d entries (last %v), want 13 ending in %q",
			len(ops), ops[len(ops)-1].ID, coreserve.AdminMutationNVDBaselineTripClose)
	}
	mux := http.NewServeMux()
	if err := coreserve.MountAdminNVDBaselineTripClose(mux, coreserve.AdminMutationDeps{}); err != nil {
		t.Fatalf("MountAdminNVDBaselineTripClose: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/nvd-baseline-trip/close", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusNotFound {
		t.Fatalf("POST /api/v0/admin/nvd-baseline-trip/close = 404, want mounted v0.9.26 handler (body %s)", rec.Body.String())
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("outbound HTTP calls = %d, want 0", got)
	}
}
