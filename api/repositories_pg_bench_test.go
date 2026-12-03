// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Repositories L1 PG latency evidence (census Required proof:
// paired bench vs the relay bound). Metric boundary: dest-side
// cost only, through the full production chain (Handler →
// repositories wave gate → family authorizer → terminal). The
// local leg answers from a fixed-body fake library and the relay
// leg from an in-process stub core, so the numbers isolate the
// seam's overhead against the flag-OFF forward — graph, PG,
// core, and network time are all excluded and no production
// wall-time claim rides them (see docs/w5-latency.md).

// repositoriesL1BenchLegs is the bench table: one census-valid
// target per flipped route.
var repositoriesL1BenchLegs = []struct {
	route string
	path  string
}{
	{"list", "/api/v0/repositories"},
	{"freshness", "/api/v0/repositories/repo-current/freshness"},
}

func repositoriesL1BenchGet(b *testing.B, handler http.Handler, path string) *httptest.ResponseRecorder {
	b.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
	return rec
}

// BenchmarkRepositoriesL1LocalRead measures the flag-ON local
// lane per flipped route.
func BenchmarkRepositoriesL1LocalRead(b *testing.B) {
	for _, leg := range repositoriesL1BenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			srv := NewServer(upstream.URL, skeletonTestKey).
				WithRepositoriesCompute(true).WithRepositoriesGraphReady(true).
				WithRepositoriesDBReady(true).
				WithRepositoriesLibrary(&countingLibrary{body: `{"local":true}`})
			handler := srv.Handler(DefaultV0Sunset)
			if rec := repositoriesL1BenchGet(b, handler, leg.path); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				repositoriesL1BenchGet(b, handler, leg.path)
			}
		})
	}
}

// BenchmarkRepositoriesL1RelayRead measures the flag-OFF
// forward for the same routes through the same chain: the
// baseline the local lane replaces.
func BenchmarkRepositoriesL1RelayRead(b *testing.B) {
	for _, leg := range repositoriesL1BenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := repositoriesL1BenchGet(b, handler, leg.path); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				repositoriesL1BenchGet(b, handler, leg.path)
			}
		})
	}
}
