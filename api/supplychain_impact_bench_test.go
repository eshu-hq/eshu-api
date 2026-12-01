// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Supply-chain L-IMPACT latency evidence (#300, #301, #302, #303).
// Metric boundary: dest-side cost only, through the full production
// chain (Handler → D6 wave gate → family authorizer → terminal)
// over a fixed-body fake library; store latency, core time, and
// network time are excluded and no production wall-time claim rides
// these numbers (the advisory bench states the same boundary).

// BenchmarkSupplyChainImpactLocalRead measures the flag-ON local
// lane per impact route.
func BenchmarkSupplyChainImpactLocalRead(b *testing.B) {
	handler := advisoryBenchServer(b)
	if rec := serveScanner(handler, "/api/v0/supply-chain/impact/findings/count", ""); rec.Code != http.StatusOK {
		b.Fatalf("warmup count = %d, want the local 200", rec.Code)
	}
	for _, leg := range []struct{ name, target string }{
		{"findings", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001"},
		{"count", "/api/v0/supply-chain/impact/findings/count?cve_id=CVE-2024-0001"},
		{"inventory", "/api/v0/supply-chain/impact/inventory?group_by=severity"},
		{"explain", "/api/v0/supply-chain/impact/explain?finding_id=f1"},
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

// BenchmarkSupplyChainImpactRelayRead measures the flag-OFF forward
// for the count route: the baseline the local lane replaces.
func BenchmarkSupplyChainImpactRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := serveScanner(handler, "/api/v0/supply-chain/impact/findings/count", ""); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v0/supply-chain/impact/findings/count"))
	}
}
