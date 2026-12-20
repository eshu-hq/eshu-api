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

// D3 latency evidence (Refs eshu-hq/eshu#9669, part of #6707). The
// terminated reader does the same single server-side fetch as the
// generic relay plus the wave gate and the family authorizer; these
// benchmarks bound that overhead per representative route so
// scripts/measure-d3-latency.sh can gate it in CI. The stub core
// answers from memory — the numbers isolate dest-side cost, not core
// or network time. Absolute deployment numbers ride the
// pinned-core-image leg at flip prep (D11).

// d3BenchServer builds a Handler over a stub core answering body for
// every route, so terminated and relay benchmarks share the same
// upstream shape.
func d3BenchServer(b *testing.B, body string) (*httptest.Server, *Server) {
	b.Helper()

	core := &stubCore{status: http.StatusOK, body: body}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	b.Cleanup(upstream.Close)

	return upstream, NewServer(skeletonTestKey)
}

// BenchmarkD3TerminatedRead measures the terminated path for a
// shared-key identity GET and admin query POST through the full
// production chain.
func BenchmarkD3TerminatedRead(b *testing.B) {
	_, srv := d3BenchServer(b, `{"data":[],"error":null,"truth":null}`)
	handler := srv.Handler(DefaultV0Sunset)

	get := authedRequest(http.MethodGet, "/api/v0/auth/admin/roles")
	post := authedRequest(http.MethodPost, "/api/v0/admin/replay-events/query")
	post.Body = io.NopCloser(strings.NewReader(`{"limit":10,"timeout_ms":5000}`))

	b.Run("get", func(b *testing.B) {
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
	b.Run("post", func(b *testing.B) {
		warmReq := post.Clone(post.Context())
		warmReq.Body = io.NopCloser(strings.NewReader(`{"limit":10,"timeout_ms":5000}`))
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, warmReq)
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req := post.Clone(post.Context())
			req.Body = io.NopCloser(strings.NewReader(`{"limit":10,"timeout_ms":5000}`))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
		}
	})
}

// BenchmarkD3RelayRead measures the explicit relay path for the
// same stub shape: the before leg the lane must not regress. The
// GET relay leg rides /api/v0/dependencies and the POST relay leg
// rides /api/v0/impact/change-surface, both via foreign-bearer
// explicit relay on their wave-mounted routes (both legs have since
// terminated natively for the shared key — dependencies in
// W8b-narrow, change-surface in the impact lane's Wave-3 — so the
// shared-key shape would run terminated-vs-terminated).
// d3RelayGet and d3RelayPost build the re-pointed relay legs shared by
// the benchmark and the StaysRelayed guard: foreign-bearer legs on their
// wave-mounted routes. Both must use these constructors so deleting a
// bearer breaks the guard instead of silently restoring
// terminated-vs-terminated.
func d3RelayGet(bearer string) *http.Request {
	get := authedRequest(http.MethodGet, "/api/v0/dependencies")
	get.Header.Set("Authorization", "Bearer "+bearer)
	return get
}

func d3RelayPost(bearer string) *http.Request {
	post := authedRequest(http.MethodPost, "/api/v0/impact/change-surface")
	post.Header.Set("Authorization", "Bearer "+bearer)
	post.Body = io.NopCloser(strings.NewReader(`{"question":"q"}`))
	return post
}

func BenchmarkD3RelayRead(b *testing.B) {
	_, srv := d3BenchServer(b, `{"data":[],"error":null,"truth":null}`)
	handler := srv.Handler(DefaultV0Sunset)

	get := d3RelayGet("foreign")
	post := d3RelayPost("foreign")

	b.Run("get", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, get.Clone(get.Context()))
		}
	})
	b.Run("post", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req := post.Clone(post.Context())
			req.Body = io.NopCloser(strings.NewReader(`{"question":"q"}`))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
		}
	})
}
