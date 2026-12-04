// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"testing"
)

// Documentation latency evidence (eshu-hq/eshu-api#213–#218;
// docs/findings-latency.md). Metric boundary: dest-side cost only,
// through the full production chain (Handler → D4 wave gate → the
// flag switch d4FamilyTerminal picked → findings seam → terminal). The
// local leg runs the real pinned
// library mux over the in-process zero-row database (handler, store
// calls through the span connector, JSON encode; no network, no PG);
// the relay leg is the flag-OFF forward through the same chain to an
// in-process stub core. PG, core, and network time are excluded, so no
// production wall-time claim rides these numbers.

// documentationBenchName is a route's sub-benchmark name.
func documentationBenchName(target string) string {
	name, _, _ := strings.Cut(strings.TrimPrefix(target, "/api/v0/documentation/"), "?")
	return strings.ReplaceAll(name, "/", "_")
}

// BenchmarkDocumentationLocalRead measures the flag-ON local lane per
// flipped route.
func BenchmarkDocumentationLocalRead(b *testing.B) {
	for _, target := range documentationRouteTargets {
		b.Run(documentationBenchName(target), func(b *testing.B) {
			_, handler, core, _ := documentationServer(b, documentationMux(b, &documentationFakeDB{}), true)
			if rec := secretsIAMBenchGet(b, handler, target); rec.Code >= http.StatusInternalServerError || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want a local non-5xx answer", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				secretsIAMBenchGet(b, handler, target)
			}
		})
	}
}

// BenchmarkDocumentationRelayRead measures the flag-OFF forward for
// the same routes through the same chain: the baseline the lane
// replaces.
func BenchmarkDocumentationRelayRead(b *testing.B) {
	for _, target := range documentationRouteTargets {
		b.Run(documentationBenchName(target), func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(b, core.handler())
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := secretsIAMBenchGet(b, handler, target); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				secretsIAMBenchGet(b, handler, target)
			}
		})
	}
}
