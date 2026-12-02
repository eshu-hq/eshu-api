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

// Impact L5 quartet latency evidence (census Required proof:
// paired bench vs the relay bound). Metric boundary: dest-side
// cost only, through the full production chain (Handler →
// impact wave gate → family authorizer → terminal). The local
// leg answers from a fixed-body fake library and the relay leg
// from an in-process stub core, so the numbers isolate the
// seam's overhead against the flag-OFF forward — graph, PG,
// core, and network time are all excluded and no production
// wall-time claim rides them (see docs/w5-latency.md).

// quartetBenchLegs is the bench table: one census-valid body
// per flipped quartet route.
var quartetBenchLegs = []struct {
	route   string
	path    string
	body    string
	needsDB bool
}{
	{"change-surface", impactChangeSurfacePath, `{"target":"payments","kind":"repository"}`, false},
	{"change-surface-investigate", impactChangeSurfaceInvestigatePath, `{"repo_id":"repo_1","topic":"auth refresh"}`, true},
	{"pre-change", impactPreChangePath, `{"repo_id":"repo_1","changed_paths":["src/a.go"]}`, true},
	{"developer-change-plan", impactDeveloperChangePlanPath, `{"repo_id":"repo_1","changed_paths":["src/a.go"],"developer_intent":"refactor auth"}`, true},
}

func quartetBenchPost(b *testing.B, handler http.Handler, path, body string) *httptest.ResponseRecorder {
	b.Helper()
	req := authedRequest(http.MethodPost, path)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// BenchmarkImpactQuartetLocalRead measures the flag-ON local
// lane per flipped quartet route.
func BenchmarkImpactQuartetLocalRead(b *testing.B) {
	for _, leg := range quartetBenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			srv := NewServer(upstream.URL, skeletonTestKey).
				WithImpactCompute(true).WithImpactGraphReady(true).
				WithImpactLibrary(&countingLibrary{body: `{"local":true}`})
			if leg.needsDB {
				srv.WithImpactDBReady(true)
			}
			handler := srv.Handler(DefaultV0Sunset)
			if rec := quartetBenchPost(b, handler, leg.path, leg.body); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				quartetBenchPost(b, handler, leg.path, leg.body)
			}
		})
	}
}

// BenchmarkImpactQuartetRelayRead measures the flag-OFF
// forward for the same routes through the same chain: the
// baseline the local lane replaces.
func BenchmarkImpactQuartetRelayRead(b *testing.B) {
	for _, leg := range quartetBenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := quartetBenchPost(b, handler, leg.path, leg.body); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				quartetBenchPost(b, handler, leg.path, leg.body)
			}
		})
	}
}
