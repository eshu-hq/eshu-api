// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Catalog local-vs-relay latency evidence (epic #69, issue #198).
// Metric boundary: dest-side cost only, through the full production
// chain (Handler -> D4 wave gate -> family authorizer -> terminal).
// The local lane answers from a fixed-body fake library and the relay
// leg from an in-process stub core, isolating seam overhead against
// the flag-OFF forward (graph, PG, core, and network time excluded).

func repositoriesCatalogBenchGet(b *testing.B, handler http.Handler, path string) *httptest.ResponseRecorder {
	b.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
	return rec
}

// BenchmarkRepositoriesCatalogLocalRead measures the flag-ON local
// lane for GET /api/v0/catalog.
func BenchmarkRepositoriesCatalogLocalRead(b *testing.B) {
	const path = "/api/v0/catalog"
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithCatalogCompute(true).WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(true).
		WithRepositoriesLibrary(&countingLibrary{body: `{"local":true}`})
	handler := srv.Handler(DefaultV0Sunset)
	if rec := repositoriesCatalogBenchGet(b, handler, path); rec.Code != http.StatusOK || core.hits != 0 {
		b.Fatalf("warmup local = %d with %d core hits, want local 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		repositoriesCatalogBenchGet(b, handler, path)
	}
}

// BenchmarkRepositoriesCatalogRelayRead measures the flag-OFF forward
// for GET /api/v0/catalog through the same chain.
func BenchmarkRepositoriesCatalogRelayRead(b *testing.B) {
	const path = "/api/v0/catalog"
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := repositoriesCatalogBenchGet(b, handler, path); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		repositoriesCatalogBenchGet(b, handler, path)
	}
}
