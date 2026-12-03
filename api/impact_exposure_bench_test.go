// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// Impact L6 trace-exposure-path latency evidence (census
// Required proof: paired bench vs the relay bound). Metric
// boundary: dest-side cost only, through the full production
// chain (Handler → impact wave gate → family authorizer →
// terminal). The local leg answers from a fixed-body fake
// library (graph- and db-ready) and the relay leg from an
// in-process stub core, so the numbers isolate the seam's
// overhead against the flag-OFF forward — graph, PG, core,
// and network time are all excluded and no production
// wall-time claim rides them (see docs/w5-latency.md).

var exposureBenchLegs = []struct {
	route string
	body  string
}{
	{"by-id", `{"source_entity_id":"ent_1"}`},
	{"by-name", `{"source":"payments","repo_id":"repo_1"}`},
}

// BenchmarkImpactExposureLocalRead measures the flag-ON local
// lane for trace-exposure-path per census valid body form.
func BenchmarkImpactExposureLocalRead(b *testing.B) {
	for _, leg := range exposureBenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			srv := NewServer(upstream.URL, skeletonTestKey).
				WithImpactCompute(true).WithImpactGraphReady(true).WithImpactDBReady(true).
				WithImpactLibrary(&countingLibrary{body: `{"local":true}`})
			handler := srv.Handler(DefaultV0Sunset)
			if rec := quartetBenchPost(b, handler, impactTraceExposurePathPath, leg.body); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				quartetBenchPost(b, handler, impactTraceExposurePathPath, leg.body)
			}
		})
	}
}

// BenchmarkImpactExposureRelayRead measures the flag-OFF
// forward for the same bodies through the same chain: the
// baseline the local lane replaces.
func BenchmarkImpactExposureRelayRead(b *testing.B) {
	for _, leg := range exposureBenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := quartetBenchPost(b, handler, impactTraceExposurePathPath, leg.body); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				quartetBenchPost(b, handler, impactTraceExposurePathPath, leg.body)
			}
		})
	}
}
