// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Capabilities #197 paired latency evidence (epic #69). Metric
// boundary: both legs run the real pinned coreserve library mux over
// the full production Handler chain (deprecation -> v1 rewrite ->
// telemetry -> authG6Seam -> leafbWaveGate -> terminal). Local serves
// in-process (flag ON, zero HTTP hops); Relay forwards over loopback
// to the same library mux (flag OFF, one HTTP hop). Network transit
// outside loopback is excluded.

// BenchmarkCapabilitiesLocalRead measures flag-ON local compute for
// GET /api/v0/capabilities through the full production chain over the
// real pinned coreserve library mux.
func BenchmarkCapabilitiesLocalRead(b *testing.B) {
	library := capabilitiesLibraryMux(b)
	_, handler, core, _ := capabilitiesServer(b, library, true, nil)

	warmup := serveCapabilitiesIdentical(handler, "/api/v0/capabilities", "")
	if warmup.Code != http.StatusOK || core.hits != 0 {
		b.Fatalf("warmup local = %d with %d core hits, want 200 and 0 hits", warmup.Code, core.hits)
	}
	req := authedRequest(http.MethodGet, "/api/v0/capabilities")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.Clone(req.Context()))
	}
}

// BenchmarkCapabilitiesRelayRead measures flag-OFF core forward for
// GET /api/v0/capabilities over loopback to the identical pinned
// coreserve library mux: the paired baseline the local lane replaces.
func BenchmarkCapabilitiesRelayRead(b *testing.B) {
	library := capabilitiesLibraryMux(b)
	upstream := newLingerServer(b, library)
	b.Cleanup(upstream.Close)

	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	warmup := serveCapabilitiesIdentical(handler, "/api/v0/capabilities", "")
	if warmup.Code != http.StatusOK {
		b.Fatalf("warmup relay = %d, want 200", warmup.Code)
	}
	req := authedRequest(http.MethodGet, "/api/v0/capabilities")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.Clone(req.Context()))
	}
}
