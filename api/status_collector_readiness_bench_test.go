// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Status #283 latency evidence. Metric boundary: dest-side cost
// only, through the full production chain (Handler -> D6 wave gate
// -> family authorizer -> terminal) over a fixed-body fake library;
// store latency, core time, and network time are excluded and no
// production wall-time claim rides these numbers.

// BenchmarkStatusCollectorReadinessLocalRead measures the flag-ON
// local lane per readiness spelling.
func BenchmarkStatusCollectorReadinessLocalRead(b *testing.B) {
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, _, _ := statusServer(b, library, true, nil)
	if rec := serveScanner(handler, "/api/v0/status/collector-readiness", ""); rec.Code != http.StatusOK {
		b.Fatalf("warmup = %d, want the local 200", rec.Code)
	}
	for _, leg := range []struct{ name, target string }{
		{"status", "/api/v0/status/collector-readiness"},
		{"alias", "/api/v0/collector-readiness"},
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

// BenchmarkStatusCollectorReadinessRelayRead measures the flag-OFF
// forward: the baseline the local lane replaces.
func BenchmarkStatusCollectorReadinessRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(b, mux)
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := serveScanner(handler, "/api/v0/status/collector-readiness", ""); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v0/status/collector-readiness"))
	}
}
