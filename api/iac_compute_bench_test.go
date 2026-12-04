// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// IaC findings latency evidence (eshu-hq/eshu-api#230, #411–#414;
// docs/findings-latency.md "IaC"). Metric boundary: dest-side cost only,
// through the full production chain (Handler → RequireAuth → IaC route
// terminal → findings seam → library). The local leg runs the real
// pinned library mux over the in-process scripted database and the
// production QueryRunner over an in-process session double (handler,
// stores, JSON decode and encode, scanner; no PG, no Neo4j, no network);
// the relay leg is the flag-OFF forward to an in-process stub core.
// PG, graph, core, and network time are excluded, so no production
// wall-time claim rides these numbers.

// BenchmarkIaCFindingsLocalRead measures the flag-ON local lane per flipped
// route.
func BenchmarkIaCFindingsLocalRead(b *testing.B) {
	for _, in := range iacValidRequests() {
		b.Run(in.name, func(b *testing.B) {
			_, handler, core, _ := iacServer(b, iacSeededMux(b, iacSeed(), &iacGraphFake{}), true, true)
			if rec := serveIaC(handler, in, "", nil); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				serveIaC(handler, in, "", nil)
			}
		})
	}
}

// BenchmarkIaCFindingsRelayRead measures the flag-OFF forward for the same
// routes through the same chain: the baseline the lane replaces.
func BenchmarkIaCFindingsRelayRead(b *testing.B) {
	for _, in := range iacValidRequests() {
		b.Run(in.name, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(b, core.handler())
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := serveIaC(handler, in, "", nil); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				serveIaC(handler, in, "", nil)
			}
		})
	}
}
