// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// #424 shared-pool probe, inverted by the bounded-wait ruling
// (Required proof 1 and the peak half of proof 4):
// resource-investigation fans its selector out 4-wide (pin
// resource_investigation_selector.go) against the shared graph
// pool's 4-slot semaphore (graphread budget.go: PoolSize ==
// ConcurrencyCap == 4). Under the superseded fail-fast
// admission this probe recorded the collapse at 06894b5 (single
// request peak 4; concurrency 2 and 4 serving 0, every request
// losing a leg to the retryable verdict). With QueryRunner's
// bounded wait the same probe must now serve every request at
// concurrency 2, 4, and 8 with peak in-flight still <= 4 —
// fan-out width became a latency term, not a correctness gate.
// The shaped leg resolves exactly one candidate so the 3-wide
// sections run, with peak recorded across both phases. The
// paired local-vs-relay benches live in
// impact_resource_bench_test.go.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const resourceInvestigationBody = `{"resource_id":"res_1"}`

// slowGraphSessions is a SessionFactory whose sessions hold
// each statement for delay, tracking peak in-flight statements
// so concurrent fan-out actually overlaps on the semaphore.
// shaped answers the corpus fake's single-candidate rows so
// the sections run; recorded parameter keys gate that.
type slowGraphSessions struct {
	delay    time.Duration
	shaped   bool
	inflight atomic.Int64
	peak     atomic.Int64
	mu       sync.Mutex
	keys     [][]string
}

func (f *slowGraphSessions) NewReadSession(context.Context) graphread.Session {
	return &slowGraphSession{f: f}
}

func (f *slowGraphSessions) Close(context.Context) error { return nil }

// countWith returns how many recorded statements bind every key.
func (f *slowGraphSessions) countWith(want ...string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, keys := range f.keys {
		ok := true
		for _, key := range want {
			if !slices.Contains(keys, key) {
				ok = false
				break
			}
		}
		if ok {
			n++
		}
	}
	return n
}

type slowGraphSession struct{ f *slowGraphSessions }

func (s *slowGraphSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	cur := s.f.inflight.Add(1)
	for {
		peak := s.f.peak.Load()
		if cur <= peak || s.f.peak.CompareAndSwap(peak, cur) {
			break
		}
	}
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	s.f.mu.Lock()
	s.f.keys = append(s.f.keys, keys)
	s.f.mu.Unlock()
	time.Sleep(s.f.delay)
	s.f.inflight.Add(-1)
	if s.f.shaped {
		return shape(cypher, false, params), nil
	}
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

// TestImpactResourceInvestigationPoolFanout is the inverted
// #424 probe: one request peaks at the 4-wide selector fan-out
// inside the 4-slot pool, and concurrency 2, 4, and 8 all serve
// 200 under the 10 ms slow sessions with peak <= 4 — against
// the recorded 0-served red under fail-fast admission.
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

	for _, concurrent := range []int{2, 4, 8} {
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
		for _, code := range codes {
			if code != http.StatusOK {
				t.Errorf("concurrency %d status = %d, want 200 for every request under bounded wait (fail-fast served 0 here)", concurrent, code)
			}
		}
		t.Logf("concurrency %d: all %d served 200, peak in-flight %d", concurrent, concurrent, slow.peak.Load())
	}
	if peak := slow.peak.Load(); peak > 4 {
		t.Fatalf("peak in-flight across concurrency waves = %d, want <= 4 slots", peak)
	}
}

// TestImpactResourceInvestigationSectionsPeak is the sections
// half of Required proof 4: shaped rows resolve exactly one
// candidate, so after the 4-wide selector the 3-wide sections
// (workloads with its sequential follow-up, incoming and
// outgoing repo paths) run; peak is recorded across both
// phases and must stay inside the 4 slots.
func TestImpactResourceInvestigationSectionsPeak(t *testing.T) {
	t.Parallel()

	slow := &slowGraphSessions{delay: 10 * time.Millisecond, shaped: true}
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
		t.Fatalf("shaped request = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"resolved"`) {
		t.Fatalf("shaped request body = %q, want the single-candidate resolved shape (sections gate on it)", rec.Body.String())
	}
	if got := slow.countWith("selector"); got < 11 {
		t.Errorf("selector statements = %d, want at least 11 (one per label)", got)
	}
	if got := slow.countWith("resource_id", "environment"); got < 1 {
		t.Error("workloads section never rendered: no resource_id+environment statement")
	}
	if got := slow.countWith("instance_ids"); got < 1 {
		t.Error("instance resolution never rendered: the 3-wide sections did not run")
	}
	peak := slow.peak.Load()
	t.Logf("selector+sections peak in-flight statements: %d (pool slots: 4)", peak)
	if peak > 4 {
		t.Fatalf("peak in-flight across selector+sections = %d, want <= 4 slots", peak)
	}
	if peak < 3 {
		t.Fatalf("peak in-flight = %d, want the fan-outs to overlap (>=3): the probe would not measure either phase", peak)
	}
}
