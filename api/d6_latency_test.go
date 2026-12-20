// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// D6 Status + SupplyChain latency evidence (Refs eshu-hq/eshu#9669,
// part of #6707). The terminated reader does the same single
// server-side fetch as the generic relay plus the wave gate and the
// family authorizer; these benchmarks bound that overhead per
// representative route so scripts/measure-d6-latency.sh can gate it in
// CI. The stub core answers from memory — the numbers isolate
// dest-side cost, not core or network time. Absolute deployment
// numbers ride the pinned-core-image leg at flip prep (D11).

// d6BenchServer builds a Handler over a stub core answering body
// for every route, so terminated and relay benchmarks share the same
// upstream shape.
func d6BenchServer(b *testing.B, body string) (*httptest.Server, *Server) {
	b.Helper()

	core := &stubCore{status: http.StatusOK, body: body}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	b.Cleanup(upstream.Close)

	return upstream, NewServer(skeletonTestKey)
}

// BenchmarkD6TerminatedRead measures the terminated path for a
// shared-key GET through the full production chain: one Status leg
// and one SupplyChain leg.
func BenchmarkD6TerminatedRead(b *testing.B) {
	_, srv := d6BenchServer(b, `{"data":[],"error":null,"truth":null}`)
	handler := srv.Handler(DefaultV0Sunset)

	statusGet := authedRequest(http.MethodGet, "/api/v0/status/pipeline")
	supplyGet := authedRequest(http.MethodGet, "/api/v0/supply-chain/impact/findings")

	b.Run("status", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, statusGet.Clone(statusGet.Context()))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, statusGet.Clone(statusGet.Context()))
		}
	})
	b.Run("supply", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, supplyGet.Clone(supplyGet.Context()))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, supplyGet.Clone(supplyGet.Context()))
		}
	})
}

// BenchmarkD6ExtraTerminatedRead measures the phase-2 terminated path
// for a shared-key GET through the full production chain: one leg per
// newly terminated extra-port route (operations live-activity leg,
// index retirements leg on both spellings), each through the same wave
// gate and family authorizer as the base lane.
func BenchmarkD6ExtraTerminatedRead(b *testing.B) {
	_, srv := d6BenchServer(b, `{"data":[],"error":null,"truth":null}`)
	handler := srv.Handler(DefaultV0Sunset)

	gets := map[string]*http.Request{
		"operations":   authedRequest(http.MethodGet, "/api/v0/status/operations"),
		"index-status": authedRequest(http.MethodGet, "/api/v0/index-status"),
		"status-index": authedRequest(http.MethodGet, "/api/v0/status/index"),
	}
	for name, get := range gets {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			warm := httptest.NewRecorder()
			handler.ServeHTTP(warm, get.Clone(get.Context()))
			if warm.Code != http.StatusServiceUnavailable {
				b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
			}
			for i := 0; i < b.N; i++ {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, get.Clone(get.Context()))
			}
		})
	}
}

// BenchmarkD6RelayRead measures the explicit relay path for the
// same stub shape: the before leg the lane must not regress. The
// legs compare different routes by necessity (the D6 paths now
// terminate); the relay leg rides GET /api/v0/dependencies via
// foreign-bearer explicit relay on its wave-mounted route
// (dependencies has since terminated natively in W8b-narrow, so the
// shared-key shape would run terminated-vs-terminated); both do
// exactly one server-side fetch, so the 1.50 bound stays a real
// pathology check.
func BenchmarkD6RelayRead(b *testing.B) {
	_, srv := d6BenchServer(b, `{"data":[],"error":null,"truth":null}`)
	handler := srv.Handler(DefaultV0Sunset)

	get := authedRequest(http.MethodGet, "/api/v0/dependencies")
	get.Header.Set("Authorization", "Bearer [REDACTED]")

	b.Run("get", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, get.Clone(get.Context()))
		}
	})
}
