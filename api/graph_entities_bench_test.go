// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// Graph-entities latency evidence (eshu-hq/eshu-api#229). Metric
// boundary: dest-side cost only, through the full production chain
// (Handler -> w8bNarrowReadGate -> serveGraphEntitiesRouted ->
// library). Local runs the real pinned coreserve mux over the
// production QueryRunner and in-process session double (handler,
// Cypher scanner, JSON encode; no Neo4j, no network); relay runs the
// flag-OFF forward to an in-process stub core.

var graphEntitiesBenchCases = []struct {
	name   string
	target string
}{
	{"counts_only", graphEntitiesPath},
	{"list_services", graphEntitiesPath + "?kind=services&limit=50"},
}

// BenchmarkGraphEntitiesLocalRead measures the flag-ON local compute
// lane for GET /api/v0/graph/entities.
func BenchmarkGraphEntitiesLocalRead(b *testing.B) {
	for _, tc := range graphEntitiesBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			_, handler, core, _ := graphEntitiesServer(b, graphEntitiesSeededMux(b, &graphEntitiesFake{}), true)
			if rec := serveGraphEntities(handler, tc.target, "", nil); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d (core=%d), want local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				serveGraphEntities(handler, tc.target, "", nil)
			}
		})
	}
}

// BenchmarkGraphEntitiesRelayRead measures the flag-OFF core forward
// baseline for the same requests through the same chain.
func BenchmarkGraphEntitiesRelayRead(b *testing.B) {
	for _, tc := range graphEntitiesBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(b, core.handler())
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := serveGraphEntities(handler, tc.target, "", nil); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d (core=%d), want forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				serveGraphEntities(handler, tc.target, "", nil)
			}
		})
	}
}
