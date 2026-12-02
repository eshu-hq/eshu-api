// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Status #292 latency evidence. Metric boundary: dest-side cost
// only, through the full production chain (Handler -> D6 wave gate
// -> family authorizer -> terminal) over a fixed-body fake library;
// store latency, core time, and network time are excluded and no
// production wall-time claim rides these numbers.

// BenchmarkStatusOperatorControlPlaneLocalRead measures the flag-ON
// local lane.
func BenchmarkStatusOperatorControlPlaneLocalRead(b *testing.B) {
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, _, _ := statusServer(b, library, true, nil)
	if rec := serveScanner(handler, "/api/v0/status/operator-control-plane", ""); rec.Code != http.StatusOK {
		b.Fatalf("warmup = %d, want the local 200", rec.Code)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v0/status/operator-control-plane"))
	}
}

// BenchmarkStatusOperatorControlPlaneRelayRead measures the flag-OFF
// forward: the baseline the local lane replaces.
func BenchmarkStatusOperatorControlPlaneRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := serveScanner(handler, "/api/v0/status/operator-control-plane", ""); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v0/status/operator-control-plane"))
	}
}
