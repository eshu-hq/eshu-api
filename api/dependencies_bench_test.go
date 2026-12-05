// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// Dependencies latency evidence (eshu-hq/eshu-api#212; census
// docs/decisions/dependencies-census.md). Metric boundary: dest-side cost
// through the full production chain (Handler -> w8bNarrowReadGate ->
// serveDependenciesRouted -> coreserve library). The local leg runs the
// real pinned coreserve mux over the production graphread QueryRunner and
// an in-process session double (handler, Cypher write-token scanner, JSON
// encode; no Neo4j, no network); the relay leg is the flag-OFF forward to
// an in-process stub core, so it includes loopback HTTP transport and
// stub-core handling while excluding real Neo4j, real core-api, and
// external network time.

var depsBenchCases = []depsCase{
	{"forward_unanchored", dependenciesPath + "?limit=10"},
	{"forward_anchored", dependenciesPath + "?direction=forward&package=@eshu/core&ecosystem=npm&limit=10"},
	{"reverse_anchored", dependenciesPath + "?direction=reverse&package=tslib&limit=10"},
}

// BenchmarkDependenciesLocalRead measures the flag-ON local lane per case.
func BenchmarkDependenciesLocalRead(b *testing.B) {
	for _, tc := range depsBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			_, handler, core, _ := depsServer(b, depsSeededMux(b, &depsGraphFake{noRecord: true}), true)
			if rec := serveDeps(handler, tc.target, "", nil); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d (core=%d), want local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				serveDeps(handler, tc.target, "", nil)
			}
		})
	}
}

// BenchmarkDependenciesRelayRead measures the flag-OFF core forward for
// the same requests through the same chain: the baseline the lane replaces.
func BenchmarkDependenciesRelayRead(b *testing.B) {
	for _, tc := range depsBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(b, core.handler())
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			if rec := serveDeps(handler, tc.target, "", nil); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d (core=%d), want forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				serveDeps(handler, tc.target, "", nil)
			}
		})
	}
}

// TestDependenciesRequestBudgetMatchesDispatchTimeout pins the invariant
// documented on DependenciesRequestBudget: it equals the relay dispatch
// timeout (see cmd/eshu-api for the companion < serverWriteTimeout check).
func TestDependenciesRequestBudgetMatchesDispatchTimeout(t *testing.T) {
	t.Parallel()

	if DependenciesRequestBudget != dispatchTimeout {
		t.Errorf("DependenciesRequestBudget = %v, want dispatchTimeout (%v)", DependenciesRequestBudget, dispatchTimeout)
	}
}
