// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// Impact L7 dual-pin latency evidence (census Required proof:
// paired bench vs the relay bound), same metric boundary as
// the quartet benches (impact_quartet_bench_test.go):
// dest-side cost only through the full production chain, the
// local leg over a fixed-body fake library (graph- and
// db-ready) and the relay leg over an in-process stub core —
// graph, PG, core, and network time excluded, no production
// wall-time claim (see docs/w5-latency.md).

// l7BenchLegs is the bench table: the census-valid body per
// flipped dual-pin route (both PG-legged).
var l7BenchLegs = []struct {
	route string
	path  string
	body  string
}{
	{"trace-deployment-chain", impactTraceDeploymentChainPath, `{"service_name":"payments"}`},
	{"deployment-config-influence", impactDeploymentConfigInfluencePath, `{"service_name":"payments"}`},
}

// BenchmarkImpactL7LocalRead measures the flag-ON local lane
// per flipped dual-pin route.
func BenchmarkImpactL7LocalRead(b *testing.B) {
	for _, leg := range l7BenchLegs {
		b.Run(leg.route, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(b, mux)
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).
				WithImpactCompute(true).WithImpactGraphReady(true).WithImpactDBReady(true).
				WithImpactLibrary(&countingLibrary{body: `{"local":true}`}).Handler(DefaultV0Sunset)
			if rec := quartetBenchPost(b, handler, leg.path, leg.body); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for range b.N {
				quartetBenchPost(b, handler, leg.path, leg.body)
			}
		})
	}
}

// BenchmarkImpactL7RelayRead measures the flag-OFF forward
// for the same routes: the baseline the local lane replaces.
func BenchmarkImpactL7RelayRead(b *testing.B) {
	for _, leg := range l7BenchLegs {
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
			for range b.N {
				quartetBenchPost(b, handler, leg.path, leg.body)
			}
		})
	}
}
