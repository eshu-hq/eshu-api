// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

var v0922SecurityTriageTargets = []string{
	securityFindingsCoveragePath,
	securityCloudTrailActivityPath,
}

// TestV0922SecurityTriageRoutes_FlagReadinessAndAuthMatrix pins flag OFF,
// DB-not-ready, graph-not-ready, unwired local 503s, gate 401s, trailing-slash
// twins, and armed dispatch for both Wave 2 security triage routes.
func TestV0922SecurityTriageRoutes_FlagReadinessAndAuthMatrix(t *testing.T) {
	t.Parallel()

	var libCalls atomic.Int64
	countedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"path":"` + r.URL.Path + `"}}`))
	})

	armed := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactLibrary(countedLib).WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	off := NewServer(skeletonTestKey).
		WithImpactCompute(false).WithImpactLibrary(countedLib).WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	dbNotReady := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactLibrary(countedLib).WithImpactGraphReady(true).WithImpactDBReady(false).
		Handler(DefaultV0Sunset)
	graphNotReady := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactLibrary(countedLib).WithImpactGraphReady(false).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	unwired := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range v0922SecurityTriageTargets {
		for _, p := range []string{target, target + "/"} {
			for _, bearer := range []string{"", "wrong-key"} {
				if rec := v0912DoReq(armed, http.MethodGet, p, "", bearer, ""); rec.Code != http.StatusUnauthorized {
					t.Fatalf("GET %s bearer=%q = %d, want 401", p, bearer, rec.Code)
				}
			}
			if rec := v0912DoReq(off, http.MethodGet, p, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("GET %s flag OFF = %d, want 503", p, rec.Code)
			}
			if rec := v0912DoReq(dbNotReady, http.MethodGet, p, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("GET %s db not ready = %d, want 503", p, rec.Code)
			}
			if rec := v0912DoReq(graphNotReady, http.MethodGet, p, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("GET %s graph not ready = %d, want 503", p, rec.Code)
			}
			if rec := v0912DoReq(unwired, http.MethodGet, p, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("GET %s unwired = %d, want 503", p, rec.Code)
			}
		}
	}
	if libCalls.Load() != 0 {
		t.Fatalf("refused legs touched library %d times, want 0", libCalls.Load())
	}

	for _, target := range v0922SecurityTriageTargets {
		for _, p := range []string{target, target + "/"} {
			rec := v0912DoReq(armed, http.MethodGet, p, "", skeletonTestKey, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s armed = %d %s, want 200", p, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), target) {
				t.Fatalf("GET %s armed body %q missing %q", p, rec.Body.String(), target)
			}
		}
	}
	if libCalls.Load() != int64(len(v0922SecurityTriageTargets)*2) {
		t.Fatalf("armed calls = %d, want %d", libCalls.Load(), len(v0922SecurityTriageTargets)*2)
	}
}
