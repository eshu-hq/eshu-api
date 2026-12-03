// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Repositories L3 content-A latency evidence (census Required
// proof: paired bench vs the relay bound). Metric boundary:
// dest-side cost only, through the full production chain
// (Handler → repositories wave gate → family authorizer →
// terminal). The local lane answers from a fixed-body fake
// library and the relay leg from an in-process stub core, so
// the numbers isolate the seam's overhead against the
// flag-OFF forward — graph, PG, core, and network time are
// all excluded and no production wall-time claim rides them
// (see docs/w5-latency.md).

// repositoriesL3BenchLegs is the bench table: one census-valid
// target per flipped route.
var repositoriesL3BenchLegs = []struct {
	route string
	path  string
}{
	{"by-language", "/api/v0/repositories/by-language?language=go"},
	{"language-inventory", "/api/v0/repositories/language-inventory"},
	{"tree", "/api/v0/repositories/repo-current/tree"},
}

func repositoriesL3BenchGet(b *testing.B, handler http.Handler, path string) *httptest.ResponseRecorder {
	b.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
	return rec
}

// BenchmarkRepositoriesL3LocalRead measures the flag-ON local
// lane per flipped route.
func BenchmarkRepositoriesL3LocalRead(b *testing.B) {
	for _, leg := range repositoriesL3BenchLegs {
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
			if rec := repositoriesL3BenchGet(b, handler, leg.path); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				repositoriesL3BenchGet(b, handler, leg.path)
			}
		})
	}
}

// BenchmarkRepositoriesL3RelayRead measures the flag-OFF
// forward for the same routes through the same chain: the
// baseline the local lane replaces.
func BenchmarkRepositoriesL3RelayRead(b *testing.B) {
	for _, leg := range repositoriesL3BenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := repositoriesL3BenchGet(b, handler, leg.path); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				repositoriesL3BenchGet(b, handler, leg.path)
			}
		})
	}
}
