// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Package-registry #250 latency evidence (census Required proof: paired
// bench vs the relay bound). Metric boundary: dest-side cost only,
// through the full production chain (Handler, wave gate, family
// authorizer, terminal). The local leg answers from a fixed-body fake
// library and the relay leg from an in-process stub core, so the numbers
// isolate the seam's overhead against the flag-OFF forward: graph,
// Postgres, core, and network time are excluded and no production
// wall-time claim rides them (see docs/w5-latency.md).

func packageRegistryDependencyChainsBenchGet(b *testing.B, handler http.Handler) *httptest.ResponseRecorder {
	b.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, packageRegistryChainsTarget+packageRegistryChainsCatalogQuery))
	return rec
}

// BenchmarkPackageRegistryDependencyChainsLocalRead measures the flag-ON local
// lane for the flipped dependency-chains route.
func BenchmarkPackageRegistryDependencyChainsLocalRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithPackageRegistryCompute(true).WithPackageRegistryGraphReady(true).
		WithPackageRegistryDBReady(true).
		WithPackageRegistryLibrary(&countingLibrary{body: `{"local":true}`})
	handler := srv.Handler(DefaultV0Sunset)
	if rec := packageRegistryDependencyChainsBenchGet(b, handler); rec.Code != http.StatusOK || core.hits != 0 {
		b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		packageRegistryDependencyChainsBenchGet(b, handler)
	}
}

// BenchmarkPackageRegistryDependencyChainsRelayRead measures the flag-OFF
// forward for the same route through the same chain: the baseline the
// local lane replaces.
func BenchmarkPackageRegistryDependencyChainsRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := packageRegistryDependencyChainsBenchGet(b, handler); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		packageRegistryDependencyChainsBenchGet(b, handler)
	}
}
