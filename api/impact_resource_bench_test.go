// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// #424 paired bench (arbiter ruling Q3.3): the would-be local
// lane (library mux over the shared-pool QueryRunner shape)
// against the relay the route keeps. The pool probe
// (impact_resource_pool_test.go) is the verdict evidence; these
// benches are the dest-side cost record for docs/w5-latency.md.
// Metric boundary matches the pilot bench: full production
// chain for the relay leg, fake graph/core, no production
// wall-time claim. At concurrency 4 the local leg's low numbers
// are the fail-fast refusal cost, not served work — see the
// probe's 0-of-4 success count.

func resourceBenchPost(b *testing.B, handler http.Handler) *httptest.ResponseRecorder {
	b.Helper()
	return serveResourceIdentical(handler, impactResourceInvestigationPath, resourceInvestigationBody)
}

func resourceBenchLibrary(b *testing.B) http.Handler {
	b.Helper()
	runner, err := graphread.NewQueryRunner(&fakeGraphSessions{}, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		b.Fatalf("NewQueryRunner: %v", err)
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		Graph: runner, APIKey: skeletonTestKey, AuthEnforcementConfigured: true,
	})
	if err != nil {
		b.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func resourceBenchRelayHandler(b *testing.B) http.Handler {
	b.Helper()
	coreServer := newLingerServer(b, resourceBenchLibrary(b))
	b.Cleanup(coreServer.Close)
	return NewServer(coreServer.URL, skeletonTestKey).Handler(DefaultV0Sunset)
}

// BenchmarkImpactResourceInvestigationRelayRead measures the
// flag-OFF forward the route keeps after the pool verdict.
func BenchmarkImpactResourceInvestigationRelayRead(b *testing.B) {
	handler := resourceBenchRelayHandler(b)
	if rec := resourceBenchPost(b, handler); rec.Code != http.StatusOK {
		b.Fatalf("warmup relay = %d, want the forwarded 200", rec.Code)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		resourceBenchPost(b, handler)
	}
}

// BenchmarkImpactResourceInvestigationLocalStandalone measures
// the would-be local lane sequentially (the one shape that
// fits the pool).
func BenchmarkImpactResourceInvestigationLocalStandalone(b *testing.B) {
	handler := resourceBenchLibrary(b)
	if rec := resourceBenchPost(b, handler); rec.Code != http.StatusOK {
		b.Fatalf("warmup local = %d, want the handler 200", rec.Code)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		resourceBenchPost(b, handler)
	}
}

func benchConcurrent4(b *testing.B, handler http.Handler) {
	b.Helper()
	b.ReportAllocs()
	per := b.N / 4
	if per == 0 {
		per = 1
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < per; i++ {
				resourceBenchPost(b, handler)
			}
		}()
	}
	wg.Wait()
}

// BenchmarkImpactResourceInvestigationRelayConcurrent4 is the
// relay leg at the re-census concurrency.
func BenchmarkImpactResourceInvestigationRelayConcurrent4(b *testing.B) {
	benchConcurrent4(b, resourceBenchRelayHandler(b))
}

// BenchmarkImpactResourceInvestigationLocalConcurrent4 is the
// would-be local leg at the re-census concurrency: mostly the
// fail-fast refusal (probe: 0 of 4 served under slow sessions).
func BenchmarkImpactResourceInvestigationLocalConcurrent4(b *testing.B) {
	benchConcurrent4(b, resourceBenchLibrary(b))
}
