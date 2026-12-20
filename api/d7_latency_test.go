// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// D7 admin-four latency evidence (Refs eshu-hq/eshu#9669, part of
// #6707). The tier-C clone does the same single server-side fetch as
// the generic relay plus the explicit route match and the family
// authorizer; these benchmarks bound that overhead per representative
// route so scripts/measure-d7-latency.sh can gate it in CI. The stub
// core answers from memory — the numbers isolate dest-side cost, not
// core or network time. Absolute deployment numbers ride the
// pinned-core-image leg at flip prep (D11).

// d7BenchServer builds a Handler over a stub core answering body for
// every route, so clone and relay benchmarks share the same upstream
// shape.
func d7BenchServer(b *testing.B, body string) (*httptest.Server, *Server) {
	b.Helper()

	core := &stubCore{status: http.StatusOK, body: body}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	b.Cleanup(upstream.Close)

	return upstream, NewServer(skeletonTestKey)
}

// BenchmarkD7NativeWrite measures the clone path for a shared-key POST
// through the full production chain: one leg per admin-four route. The
// callers carry zero bodies (the D7 clones forward whatever the caller
// sends; the benchmark isolates route-match plus authorizer cost, not
// body parsing).
func BenchmarkD7NativeWrite(b *testing.B) {
	_, srv := d7BenchServer(b, `{"status":"accepted"}`)
	handler := srv.Handler(DefaultV0Sunset)

	deadLetterPost := authedRequest(http.MethodPost, "/api/v0/admin/dead-letter")
	reindexPost := authedRequest(http.MethodPost, "/api/v0/admin/reindex")
	backfillPost := authedRequest(http.MethodPost, "/api/v0/admin/backfill")
	skipPost := authedRequest(http.MethodPost, "/api/v0/admin/skip")

	b.Run("dead-letter", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, deadLetterPost.Clone(deadLetterPost.Context()))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, deadLetterPost.Clone(deadLetterPost.Context()))
		}
	})
	b.Run("reindex", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, reindexPost.Clone(reindexPost.Context()))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, reindexPost.Clone(reindexPost.Context()))
		}
	})
	b.Run("backfill", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, backfillPost.Clone(backfillPost.Context()))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, backfillPost.Clone(backfillPost.Context()))
		}
	})
	b.Run("skip", func(b *testing.B) {
		b.ReportAllocs()
		warm := httptest.NewRecorder()
		handler.ServeHTTP(warm, skipPost.Clone(skipPost.Context()))
		if warm.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
		}
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, skipPost.Clone(skipPost.Context()))
		}
	})
}

// BenchmarkD7RelayWrite measures the explicit relay path for the
// same stub shape: the before leg the lane must not regress. The
// legs compare different routes by necessity (the D7 paths now
// clone); the relay leg rides POST /api/v0/impact/change-surface
// via foreign-bearer explicit relay on its wave-mounted route
// (change-surface has since terminated natively in the impact
// lane's Wave-3, so the shared-key shape would run
// terminated-vs-terminated); both do exactly one server-side fetch,
// so the 1.50 bound stays a real pathology check.
// d7RelayPost builds the re-pointed relay leg shared by the benchmark and
// the StaysRelayed guard: foreign-bearer POST change-surface on its
// wave-mounted route. Both must use this constructor so deleting the bearer
// breaks the guard instead of silently restoring terminated-vs-terminated.
func d7RelayPost(bearer string) *http.Request {
	post := authedRequest(http.MethodPost, "/api/v0/impact/change-surface")
	post.Header.Set("Authorization", "Bearer "+bearer)
	return post
}

func BenchmarkD7RelayWrite(b *testing.B) {
	_, srv := d7BenchServer(b, `{"status":"accepted"}`)
	handler := srv.Handler(DefaultV0Sunset)

	post := d7RelayPost("foreign")

	b.Run("post", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, post.Clone(post.Context()))
		}
	})
}
