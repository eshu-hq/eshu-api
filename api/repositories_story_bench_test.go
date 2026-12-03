// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Repositories L6 story latency evidence (census Required
// proof: paired bench vs the relay bound). Metric boundary:
// dest-side cost only, through the full production chain
// (Handler → story wave gate → storyReadGate → family
// authorizer → terminal). The local lane answers from a
// fixed-body fake library and the relay leg from an
// in-process stub core, so the numbers isolate the seam's
// overhead against the flag-OFF forward — graph, PG, core,
// and network time are all excluded and no production
// wall-time claim rides them (see docs/w5-latency.md).

// repositoriesL6BenchLegs is the bench table: one census-valid
// target for the flipped route.
var repositoriesL6BenchLegs = []struct {
	route string
	path  string
}{
	{"story", "/api/v0/repositories/repo-current/story"},
}

func repositoriesL6BenchGet(b *testing.B, handler http.Handler, path string) *httptest.ResponseRecorder {
	b.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
	return rec
}

// BenchmarkRepositoriesL6LocalRead measures the flag-ON local
// lane for the flipped route.
func BenchmarkRepositoriesL6LocalRead(b *testing.B) {
	for _, leg := range repositoriesL6BenchLegs {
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
			if rec := repositoriesL6BenchGet(b, handler, leg.path); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				repositoriesL6BenchGet(b, handler, leg.path)
			}
		})
	}
}

// BenchmarkRepositoriesL6RelayRead measures the flag-OFF
// forward for the same route through the same chain: the
// baseline the local lane replaces.
func BenchmarkRepositoriesL6RelayRead(b *testing.B) {
	for _, leg := range repositoriesL6BenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := repositoriesL6BenchGet(b, handler, leg.path); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				repositoriesL6BenchGet(b, handler, leg.path)
			}
		})
	}
}
