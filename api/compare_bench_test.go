// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Compare #399 paired local-vs-relay latency benchmark.
// Metric boundary: dest-side dispatch and handler overhead only,
// through the full production chain (Handler, compareReadGate, family
// authorizer, compareWaveTerminal). The local leg runs the real pinned
// coreserve library mux over in-process noRecord graph and PostgreSQL
// doubles (handler, write-token scanner, JSON decode/encode; no live
// Neo4j, no live PG, no network), whereas the relay leg crosses a real
// loopback HTTP hop to an in-process stub core. Because the relay leg
// includes loopback TCP/HTTP serialization while the local leg excludes
// real Neo4j and PostgreSQL I/O, these numbers isolate dest-side seam
// cost only and support no production wall-time claim.

const compareBenchBody = `{"workload_id":"workload:repo-1:orders","left":"qa","right":"prod"}`

func compareBenchPostReq(b *testing.B, handler http.Handler) *httptest.ResponseRecorder {
	b.Helper()
	return serveCompareReq(handler, compareTarget, compareBenchBody, "")
}

// BenchmarkCompareEnvironmentsLocalRead measures the flag-ON local
// compute lane for POST /api/v0/compare/environments.
func BenchmarkCompareEnvironmentsLocalRead(b *testing.B) {
	graph := newCompareFakeGraph()
	graph.noRecord = true
	pg := newCompareFakePG()
	pg.noRecord = true
	lib := compareLibraryOver(b, comparePGDB(b, pg), graph)
	h := newCompareHarness(b, lib, true, true)
	if rec := compareBenchPostReq(b, h.handler); rec.Code != http.StatusOK || h.core.hits != 0 {
		b.Fatalf("warmup local = %d with %d core hits, want local 200", rec.Code, h.core.hits)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		compareBenchPostReq(b, h.handler)
	}
}

// BenchmarkCompareEnvironmentsRelayRead measures the flag-OFF loopback
// forward baseline for POST /api/v0/compare/environments through the
// same production chain.
func BenchmarkCompareEnvironmentsRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := compareBenchPostReq(b, handler); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		compareBenchPostReq(b, handler)
	}
}
