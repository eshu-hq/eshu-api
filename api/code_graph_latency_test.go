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

// Code-graph latency evidence (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#121). The terminated reader does the same single
// server-side fetch as the generic relay plus the wave gate and the
// family authorizer; these benchmarks bound that overhead for the
// four G-a POSTs. The stub core answers from memory — the numbers
// isolate dest-side cost, not core or network time. Absolute
// deployment numbers ride the pinned-core-image leg at flip prep
// (D11).

// codeGraphBenchServer builds a Handler over a stub core answering
// body for every route, so terminated and relay benchmarks share the
// same upstream shape.
func codeGraphBenchServer(b *testing.B, body string) (*httptest.Server, *Server) {
	b.Helper()

	core := &stubCore{status: http.StatusOK, body: body}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	b.Cleanup(upstream.Close)

	return upstream, NewServer(skeletonTestKey)
}

// codeGraphBenchPost builds one shared-key G-a POST with a
// representative body, rebuilt per iteration since the server consumes
// it.
func codeGraphBenchPost(path, body string) *http.Request {
	post := authedRequest(http.MethodPost, path)
	post.Body = io.NopCloser(strings.NewReader(body))
	post.ContentLength = int64(len(body))
	return post
}

// BenchmarkCodeGraphTerminatedRead measures the terminated path for
// shared-key graph calls through the full production chain: one leg
// per wave route through the same wave gate and family authorizer.
func BenchmarkCodeGraphTerminatedRead(b *testing.B) {
	_, srv := codeGraphBenchServer(b, `{"chains":[]}`)
	handler := srv.Handler(DefaultV0Sunset)

	b.Run("call-chain-post", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, codeGraphBenchPost(codeGraphCallChainPath, codeGraphCallChainBodies[0]))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, codeGraphBenchPost(codeGraphCallChainPath, codeGraphCallChainBodies[0]))
		}
	})
	b.Run("compare-post", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, codeGraphBenchPost(codeGraphComparePath, codeGraphCompareBodies[0]))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, codeGraphBenchPost(codeGraphComparePath, codeGraphCompareBodies[0]))
		}
	})
	b.Run("metrics-post", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, codeGraphBenchPost(codeGraphMetricsPath, codeGraphMetricsBodies[0]))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, codeGraphBenchPost(codeGraphMetricsPath, codeGraphMetricsBodies[0]))
		}
	})
	b.Run("callers-post", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, codeGraphBenchPost(codeGraphRouteCallers, codeGraphCallersBodies[0]))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, codeGraphBenchPost(codeGraphRouteCallers, codeGraphCallersBodies[0]))
		}
	})
	b.Run("detect-changes-post", func(b *testing.B) {
		b.ReportAllocs()
		body := `{"repo_id":"repository:r1","changed_files":[{"path":"pkg/a.go","status":"modified"}]}`
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, codeGraphBenchPost(codeDetectChangesPath, body))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, codeGraphBenchPost(codeDetectChangesPath, body))
		}
	})
	b.Run("repo-map-post", func(b *testing.B) {
		b.ReportAllocs()
		body := `{"repo_id":"repository:r1","max_hubs":20,"max_clusters":15,"max_bytes":6000}`
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, codeGraphBenchPost(codeRepoMapPath, body))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, codeGraphBenchPost(codeRepoMapPath, body))
		}
	})
}

// BenchmarkCodeGraphOffRead measures the explicit relay path for
// the same stub shape: the relay leg rides POST
// /api/v0/impact/change-surface via foreign-bearer explicit relay on
// its wave-mounted route (change-surface has since terminated
// natively in the impact lane's Wave-3, so the shared-key shape
// would run terminated-vs-terminated). It does exactly one
// server-side fetch, so the 1.50 bound stays a real pathology check.
// codeGraphRelayPost builds the re-pointed relay leg shared by the
// benchmark and the StaysRelayed guard: foreign-bearer POST change-surface
// on its wave-mounted route. Both must use this constructor so deleting the
// bearer breaks the guard instead of silently restoring
// terminated-vs-terminated.
func codeGraphRelayPost(bearer string) *http.Request {
	post := authedRequest(http.MethodPost, "/api/v0/impact/change-surface")
	post.Body = io.NopCloser(strings.NewReader(`{"query":"q"}`))
	post.ContentLength = int64(len(`{"query":"q"}`))
	post.Header.Set("Authorization", "Bearer "+bearer)
	return post
}

func BenchmarkCodeGraphOffRead(b *testing.B) {
	_, srv := codeGraphBenchServer(b, `{"chains":[]}`)
	handler := srv.Handler(DefaultV0Sunset)

	b.Run("post-relay", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			post := codeGraphRelayPost("foreign")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, post)
		}
	})
}
