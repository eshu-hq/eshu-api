// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Impact #415 pilot latency evidence (census Required proof 1:
// paired bench vs the relay bound). Metric boundary: dest-side
// cost only, through the full production chain (Handler → impact
// wave gate → family authorizer → terminal). The local leg
// answers from a fixed-body fake library and the relay leg from
// an in-process stub core, so the numbers isolate the seam's
// overhead against the flag-OFF forward — graph latency, core
// time, and network time are all excluded and no production
// wall-time claim rides them (see docs/w5-latency.md).

func blastBenchPost(b *testing.B, handler http.Handler) *httptest.ResponseRecorder {
	b.Helper()
	req := authedRequest(http.MethodPost, impactBlastRadiusPath)
	req.Body = io.NopCloser(strings.NewReader(blastRepositoryBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// BenchmarkImpactBlastRadiusLocalRead measures the flag-ON local
// lane for the pilot route.
func BenchmarkImpactBlastRadiusLocalRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithImpactCompute(true).WithImpactGraphReady(true).
		WithImpactLibrary(&countingLibrary{body: `{"local":true}`})
	handler := srv.Handler(DefaultV0Sunset)
	if rec := blastBenchPost(b, handler); rec.Code != http.StatusOK || core.hits != 0 {
		b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		blastBenchPost(b, handler)
	}
}

// BenchmarkImpactBlastRadiusRelayRead measures the flag-OFF
// forward for the same route through the same chain: the
// baseline the local lane replaces.
func BenchmarkImpactBlastRadiusRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := blastBenchPost(b, handler); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		blastBenchPost(b, handler)
	}
}
