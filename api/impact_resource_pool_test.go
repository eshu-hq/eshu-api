// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// #424 shared-pool re-census probe (arbiter ruling Q3.3, census
// L4): resource-investigation fans its selector out 4-wide
// (pin resource_investigation_selector.go) against the shared
// graph pool's 4-slot fail-fast semaphore (graphread budget.go:
// PoolSize == ConcurrencyCap == 4). Before the route flips
// local, this probe measures, through the standalone library
// mux over a QueryRunner on slow fake sessions: the peak
// in-flight statements of one request (does a lone request fit
// the pool?), and the status distribution of 4 concurrent
// requests (does contention fail fast as the retryable 503, the
// documented dark-safe shape, or worse?). The paired
// local-vs-relay benches live in impact_resource_bench_test.go.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const impactResourceInvestigationPath = "/api/v0/impact/resource-investigation"

const resourceInvestigationBody = `{"resource_id":"res_1"}`

// slowGraphSessions is a SessionFactory whose sessions hold
// each statement for delay, tracking peak in-flight statements
// so concurrent fan-out actually overlaps on the semaphore.
type slowGraphSessions struct {
	delay    time.Duration
	inflight atomic.Int64
	peak     atomic.Int64
}

func (f *slowGraphSessions) NewReadSession(context.Context) graphread.Session {
	return &slowGraphSession{f: f}
}

func (f *slowGraphSessions) Close(context.Context) error { return nil }

type slowGraphSession struct{ f *slowGraphSessions }

func (s *slowGraphSession) Run(_ context.Context, _ string, _ map[string]any, _ time.Duration) ([]map[string]any, error) {
	cur := s.f.inflight.Add(1)
	for {
		peak := s.f.peak.Load()
		if cur <= peak || s.f.peak.CompareAndSwap(peak, cur) {
			break
		}
	}
	time.Sleep(s.f.delay)
	s.f.inflight.Add(-1)
	return nil, nil
}

func (s *slowGraphSession) Close(context.Context) error { return nil }

func serveResourceIdentical(handler http.Handler, target, body string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodPost, target)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(correlationHeader, "pool-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestImpactResourceInvestigationPoolFanout is the #424 pool
// re-census: one request must fit the 4-slot pool (peak <= 4,
// handler 200), and 4 concurrent requests must degrade only
// into the retryable unavailable verdict, never a hang, panic,
// or a 500 that would name a pool defect.
func TestImpactResourceInvestigationPoolFanout(t *testing.T) {
	t.Parallel()

	slow := &slowGraphSessions{delay: 10 * time.Millisecond}
	runner, err := graphread.NewQueryRunner(slow, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	library := impactBlastMux(t, nil, runner)

	rec := serveResourceIdentical(library, impactResourceInvestigationPath, resourceInvestigationBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("single request = %d %q, want the handler 200: a lone 4-wide fan-out must fit the 4-slot pool", rec.Code, rec.Body.String())
	}
	peak := slow.peak.Load()
	t.Logf("single request peak in-flight statements: %d (pool slots: 4)", peak)
	if peak > 4 {
		t.Fatalf("peak in-flight = %d, want <= 4 slots", peak)
	}
	if peak < 2 {
		t.Fatalf("peak in-flight = %d, want the selector fan-out to overlap (>1): the probe would not measure contention", peak)
	}

	for _, concurrent := range []int{2, 4} {
		var wg sync.WaitGroup
		codes := make([]int, concurrent)
		for i := range concurrent {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = serveResourceIdentical(library, impactResourceInvestigationPath, resourceInvestigationBody).Code
			}()
		}
		wg.Wait()
		ok, unavailable := 0, 0
		for _, code := range codes {
			switch code {
			case http.StatusOK:
				ok++
			case http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				unavailable++
			default:
				t.Errorf("concurrency %d status = %d, want 200 or the retryable graph verdict (503/504)", concurrent, code)
			}
		}
		// Recorded verdict (census L4 outcome): the 4-wide
		// fan-out equals the 4-slot pool, so every leg of every
		// request must win a slot while no other graph consumer
		// runs; under any overlap a refused leg fails the whole
		// request with the retryable verdict. Degradation stays
		// graceful (no 500, hang, or panic), but local throughput
		// collapses where the relay (core's own pool) serves —
		// the route does not flip on this pool.
		t.Logf("concurrency %d: %d ok, %d retryable-unavailable, peak in-flight %d", concurrent, ok, unavailable, slow.peak.Load())
	}
}
