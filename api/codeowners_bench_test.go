// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Codeowners #205 paired local-vs-relay latency benchmark.
// Metric boundary: dest-side dispatch overhead only, through the full
// production chain (Handler, w8bNarrowReadGate, family authorizer,
// terminal). The local leg serves a fixed-body fake library and the
// relay leg forwards to an in-process stub core, isolating the seam
// overhead from Neo4j, PostgreSQL, core, and network latency.

func codeownersBenchGet(b *testing.B, handler http.Handler) *httptest.ResponseRecorder {
	b.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, codeownersQuery("repository_id=repo-a")))
	return rec
}

// BenchmarkCodeownersOwnershipLocalRead measures the flag-ON local
// compute lane for GET /api/v0/codeowners/ownership.
func BenchmarkCodeownersOwnershipLocalRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).
		WithCodeownersCompute(true).
		WithCodeownersGraphReady(true).
		WithCodeownersDBReady(true).
		WithCodeownersLibrary(&countingLibrary{body: `{"local":true}`}).
		Handler(DefaultV0Sunset)
	if rec := codeownersBenchGet(b, handler); rec.Code != http.StatusOK || core.hits != 0 {
		b.Fatalf("warmup local = %d with %d core hits, want local 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		codeownersBenchGet(b, handler)
	}
}

// BenchmarkCodeownersOwnershipRelayRead measures the flag-OFF forward
// baseline for GET /api/v0/codeowners/ownership through the same chain.
func BenchmarkCodeownersOwnershipRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := codeownersBenchGet(b, handler); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		codeownersBenchGet(b, handler)
	}
}
