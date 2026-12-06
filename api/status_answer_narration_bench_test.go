// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Status #282 paired latency evidence (epic #69). Metric boundary: both
// legs run the real pinned coreserve library mux (with NarrationPosture
// wired for the active/configured env arm, storeReady=false,
// graphReady=false) over the full production Handler chain (deprecation
// -> v1 rewrite -> telemetry -> W8a wave gate -> W8a family authorizer
// -> terminal). Local serves in-process (flag ON, zero HTTP hops); Relay
// forwards over loopback to the identical library mux (flag OFF, one
// HTTP hop). Network transit outside loopback is excluded and no
// production wall-time claim rides these numbers.

// BenchmarkStatusAnswerNarrationLocalRead measures flag-ON local compute
// for GET /api/v0/status/answer-narration through the full production
// chain over the real pinned coreserve library mux.
func BenchmarkStatusAnswerNarrationLocalRead(b *testing.B) {
	library := statusAnswerNarrationLibraryMux(b, answerNarrationEnvArms[2].vars)
	_, handler, core, _ := statusServer(b, library, false, nil)

	warmup := serveScannerIdentical(handler, "/api/v0/status/answer-narration", "")
	if warmup.Code != http.StatusOK || core.hits != 0 || !strings.Contains(warmup.Body.String(), `"state":"available"`) {
		b.Fatalf("warmup local = %d %q with %d core hits, want 200 available and 0 hits", warmup.Code, warmup.Body.String(), core.hits)
	}
	req := authedRequest(http.MethodGet, "/api/v0/status/answer-narration")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.Clone(req.Context()))
		if rec.Code != http.StatusOK {
			b.Fatalf("local status = %d, want 200", rec.Code)
		}
	}
}

// BenchmarkStatusAnswerNarrationRelayRead measures flag-OFF W8a core
// forward for GET /api/v0/status/answer-narration over loopback to the
// identical pinned coreserve library mux: the paired baseline the local
// lane replaces.
func BenchmarkStatusAnswerNarrationRelayRead(b *testing.B) {
	library := statusAnswerNarrationLibraryMux(b, answerNarrationEnvArms[2].vars)
	upstream := newLingerServer(b, library)
	b.Cleanup(upstream.Close)

	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	warmup := serveScannerIdentical(handler, "/api/v0/status/answer-narration", "")
	if warmup.Code != http.StatusOK || !strings.Contains(warmup.Body.String(), `"state":"available"`) {
		b.Fatalf("warmup relay = %d %q, want 200 available", warmup.Code, warmup.Body.String())
	}
	req := authedRequest(http.MethodGet, "/api/v0/status/answer-narration")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.Clone(req.Context()))
		if rec.Code != http.StatusOK {
			b.Fatalf("relay status = %d, want 200", rec.Code)
		}
	}
}
