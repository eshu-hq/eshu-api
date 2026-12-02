// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// #424 paired bench (arbiter ruling (c) Required proof 5): the
// local lane (library mux over the shared-pool QueryRunner)
// against the relay the route kept before the flip. The pool
// probe (impact_resource_pool_test.go) is the verdict evidence;
// these benches are the dest-side cost record for
// docs/w5-latency.md. Metric boundary matches the pilot bench:
// full production chain for the relay leg, fake graph/core, no
// production wall-time claim. Every bench counts 200s on its
// warmup and measured path and fails on any other status, so
// the LocalConcurrent4 numbers are served work — under the
// superseded fail-fast admission they measured the refusal
// cost while the probe served 0 of 4.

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

// benchServed runs the sequential measured loop, failing the
// bench unless every iteration is served work (200).
func benchServed(b *testing.B, handler http.Handler, leg string) {
	b.Helper()
	if rec := resourceBenchPost(b, handler); rec.Code != http.StatusOK {
		b.Fatalf("warmup %s = %d, want the served 200", leg, rec.Code)
	}
	b.ReportAllocs()
	served := 0
	for i := 0; i < b.N; i++ {
		if rec := resourceBenchPost(b, handler); rec.Code == http.StatusOK {
			served++
		}
	}
	if served != b.N {
		b.Fatalf("%s served %d of %d: bench numbers must be served work, not refusals", leg, served, b.N)
	}
}

// BenchmarkImpactResourceInvestigationRelayRead measures the
// pre-flip forward (the relay bound).
func BenchmarkImpactResourceInvestigationRelayRead(b *testing.B) {
	benchServed(b, resourceBenchRelayHandler(b), "relay")
}

// BenchmarkImpactResourceInvestigationLocalStandalone measures
// the local lane sequentially: concurrency-1 latency must show
// no regression from the bounded wait.
func BenchmarkImpactResourceInvestigationLocalStandalone(b *testing.B) {
	benchServed(b, resourceBenchLibrary(b), "local")
}

func benchConcurrent4(b *testing.B, handler http.Handler, leg string) {
	b.Helper()
	if rec := resourceBenchPost(b, handler); rec.Code != http.StatusOK {
		b.Fatalf("warmup %s = %d, want the served 200", leg, rec.Code)
	}
	b.ReportAllocs()
	per := b.N / 4
	if per == 0 {
		per = 1
	}
	var served atomic.Int64
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < per; i++ {
				if rec := resourceBenchPost(b, handler); rec.Code == http.StatusOK {
					served.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if want := int64(4 * per); served.Load() != want {
		b.Fatalf("%s served %d of %d: bench numbers must be served work, not refusals", leg, served.Load(), want)
	}
}

// BenchmarkImpactResourceInvestigationRelayConcurrent4 is the
// relay leg at the re-census concurrency.
func BenchmarkImpactResourceInvestigationRelayConcurrent4(b *testing.B) {
	benchConcurrent4(b, resourceBenchRelayHandler(b), "relay concurrent4")
}

// BenchmarkImpactResourceInvestigationLocalConcurrent4 is the
// local leg at the re-census concurrency: served work under
// bounded wait (the fail-fast era measured refusals here).
func BenchmarkImpactResourceInvestigationLocalConcurrent4(b *testing.B) {
	benchConcurrent4(b, resourceBenchLibrary(b), "local concurrent4")
}
