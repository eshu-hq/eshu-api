// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Supply-chain L-ADV latency evidence (eshu-hq/eshu-api#295, #296,
// #310). Metric boundary: dest-side cost only, through the full
// production chain (Handler → D6 wave gate → family authorizer →
// terminal). The local legs answer from a fixed-body fake library
// and the relay leg from an in-process stub core, so the numbers
// isolate the seam's overhead against the flag-OFF forward — store
// latency, core time, and network time are all excluded and no
// production wall-time claim rides them (pool sizing and the
// primary-pin rationale live in
// docs/decisions/supplychain-read-census.md).

// advisoryBenchServer builds the flag-ON store-ready Handler over a
// fixed-body fake library and a stub core.
func advisoryBenchServer(b *testing.B) http.Handler {
	b.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithSupplyChainCompute(true).WithSupplyChainStoreReady(true).
		WithSupplyChainLibrary(&countingLibrary{body: `{"local":true}`})
	handler := srv.Handler(DefaultV0Sunset)
	// Verify the work actually runs before timing it.
	if rec := serveScanner(handler, "/api/v0/supply-chain/advisories?limit=10", ""); rec.Code != http.StatusOK {
		b.Fatalf("warmup catalog = %d, want the local 200", rec.Code)
	}
	return handler
}

// BenchmarkSupplyChainAdvisoryLocalRead measures the flag-ON local
// lane per advisory route.
func BenchmarkSupplyChainAdvisoryLocalRead(b *testing.B) {
	handler := advisoryBenchServer(b)
	for _, leg := range []struct{ name, target string }{
		{"catalog", "/api/v0/supply-chain/advisories?limit=10"},
		{"evidence", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001"},
		{"detail", "/api/v0/supply-chain/vulnerabilities/CVE-2024-0001"},
	} {
		b.Run(leg.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, authedRequest(http.MethodGet, leg.target))
			}
		})
	}
}

// BenchmarkSupplyChainAdvisoryRelayRead measures the flag-OFF
// forward for the catalog route through the same chain: the
// baseline the local lane replaces.
func BenchmarkSupplyChainAdvisoryRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := serveScanner(handler, "/api/v0/supply-chain/advisories?limit=10", ""); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v0/supply-chain/advisories?limit=10"))
	}
}
