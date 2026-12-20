// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Wave-2 Content latency evidence (Refs eshu-hq/eshu#9669, D13
// tracker eshu-hq/eshu#10491, satellite eshu-hq/eshu-api#72). The
// terminated reader does the same single server-side fetch as the
// generic relay plus the wave gate and the family authorizer; these
// benchmarks bound that overhead per representative route so
// scripts/measure-content-latency.sh can gate it in CI. The stub core
// answers from memory — the numbers isolate dest-side cost, not core
// or network time. Absolute deployment numbers ride the pinned-core
// image leg at flip prep (D11).

// contentBenchServer builds a Handler over a stub core answering body
// for every route, so terminated and relay benchmarks share the same
// upstream shape.
func contentBenchServer(b *testing.B, body string) (*httptest.Server, *Server) {
	b.Helper()

	core := &stubCore{status: http.StatusOK, body: body}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	b.Cleanup(upstream.Close)

	return upstream, NewServer(skeletonTestKey)
}

// BenchmarkContentTerminatedRead measures the terminated path for a
// shared-key POST through the full production chain: one leg per wave
// route through the same wave gate and family authorizer.
func BenchmarkContentTerminatedRead(b *testing.B) {
	_, srv := contentBenchServer(b, `{"repo_id":"repo-1"}`)
	handler := srv.Handler(DefaultV0Sunset)

	legs := map[string]struct {
		path string
		body string
	}{
		"files-read":    {"/api/v0/content/files/read", `{"repo_id":"repo-1","relative_path":"src/app.go"}`},
		"files-lines":   {"/api/v0/content/files/lines", `{"repo_id":"repo-1","relative_path":"src/app.go","start_line":2,"end_line":4}`},
		"entities-read": {"/api/v0/content/entities/read", `{"entity_id":"entity-1"}`},
	}
	for name, leg := range legs {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			warm := httptest.NewRecorder()
			handler.ServeHTTP(warm, contentAuthedPost(leg.path, leg.body, "application/json"))
			if warm.Code != http.StatusServiceUnavailable {
				b.Fatalf("warmup = %d, want %d", warm.Code, http.StatusServiceUnavailable)
			}
			for i := 0; i < b.N; i++ {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, contentAuthedPost(leg.path, leg.body, "application/json"))
			}
		})
	}
}

// BenchmarkContentRelayRead (pre-P8 name) measures the former relay
// leg, now the fail-closed local path, for the same caller and stub
// shape: the before leg the lane must not regress. The legs compare
// different routes by necessity (the wave paths now terminate; the W6
// scan lane terminated the last code POST too, so this leg rides the
// wave-mounted impact change-surface POST via a foreign bearer, which
// fails closed locally with 401 and zero core contact); the bound
// stays a real pathology check on that local deny path.
func BenchmarkContentRelayRead(b *testing.B) {
	_, srv := contentBenchServer(b, `{"results":[]}`)
	handler := srv.Handler(DefaultV0Sunset)

	b.Run("post", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			req := contentAuthedPost("/api/v0/impact/change-surface", `{"query":"render"}`, "application/json")
			req.Header.Set("Authorization", "Bearer [REDACTED]")
			handler.ServeHTTP(rec, req)
		}
	})
}

// TestContentRelayLegStaysRelayed (pre-P8 name) proves the no-relay
// premise the benchmarks above rest on: a foreign bearer on the
// wave-mounted POST /api/v0/impact/change-surface fails closed
// locally with 401, an unconfigured shared-key call answers the local
// 503, and both record zero core hits and no relay-lane dispatches —
// the terminated-vs-dispatch comparison stays honest.
func TestContentRelayLegStaysRelayed(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"results":[]}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	rec := httptest.NewRecorder()
	req := contentAuthedPost("/api/v0/impact/change-surface", `{"query":"render"}`, "application/json")
	req.Header.Set("Authorization", "Bearer [REDACTED]")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("foreign status = %d, want fail-closed 401", rec.Code)
	}
	sharedRec := httptest.NewRecorder()
	handler.ServeHTTP(sharedRec, contentAuthedPost("/api/v0/impact/change-surface", `{"query":"render"}`, "application/json"))
	if sharedRec.Code != http.StatusServiceUnavailable || core.hits != 0 {
		t.Fatalf("unconfigured status = %d core=%d, want local 503 and 0 core hits", sharedRec.Code, core.hits)
	}
	snap := tel.snapshot()
	if snap.dispatches["impact"][viaNative][outcomeLocal503] != 1 {
		t.Errorf("impact dispatches = %v, want 1 native local_503", snap.dispatches["impact"])
	}
	for _, lanes := range snap.dispatches {
		if lanes[viaRelay] != nil {
			t.Errorf("dispatches = %v, want no relay lane rows in standalone mode", snap.dispatches)
		}
	}
}
