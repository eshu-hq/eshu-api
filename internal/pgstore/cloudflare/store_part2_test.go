// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cloudflare

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

func TestOriginCandidateStoreShortTTLCache(t *testing.T) {
	t.Parallel()

	t.Run("default_30s_ttl_hits_then_refreshes_and_isolates_payloads", func(t *testing.T) {
		t.Parallel()
		observed := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		current := observed
		var mu sync.Mutex
		payloadBytes := []byte(`{"resource_type":"aws_cloudfront_distribution","tag":"v1"}`)
		calls := 0
		watermarkCalls := 0
		stubQ := &queryDispatchStub{
			fn: func(query string) db.Rows {
				mu.Lock()
				defer mu.Unlock()
				if strings.Contains(query, "AS watermark") {
					watermarkCalls++
					return &stubRows{data: [][]any{{"1|aws:1:us-east-1:cloudfront=g-1@2026-12-07T12:00:00.000000Z"}}}
				}
				calls++
				return &stubRows{
					data: [][]any{
						{"f-1", "aws:1:us-east-1:cloudfront", "g-1", "aws_resource", append([]byte(nil), payloadBytes...), observed},
					},
				}
			},
		}
		store := NewOriginCandidateStore(stubQ)
		if store.CacheTTL != DefaultOriginCandidateCacheTTL {
			t.Fatalf("NewOriginCandidateStore().CacheTTL = %s, want %s", store.CacheTTL, DefaultOriginCandidateCacheTTL)
		}
		store.now = func() time.Time { return current }

		res1, err := store.LoadOriginCandidates(context.Background())
		if err != nil {
			t.Fatalf("call 1 error = %v", err)
		}
		if res1.Facts.Len() != 1 || calls != 1 || watermarkCalls != 1 {
			t.Fatalf("call 1 facts=%d calls=%d watermarkCalls=%d, want 1/1/1", res1.Facts.Len(), calls, watermarkCalls)
		}

		// Callers only get copies: mutating them cannot reach the cached snapshot.
		mine := slices.Collect(res1.Facts.All())
		mine[0].Payload = "X"
		mine[0].FactID = "mutated"
		res1.Facts = NewOriginCandidateFacts()

		current = current.Add(29 * time.Second)
		mu.Lock()
		payloadBytes = []byte(`{"resource_type":"aws_cloudfront_distribution","tag":"v2"}`)
		mu.Unlock()
		res2, err := store.LoadOriginCandidates(context.Background())
		if err != nil {
			t.Fatalf("call 2 error = %v", err)
		}
		if calls != 1 || watermarkCalls != 2 {
			t.Fatalf("call 2 within 30s with unchanged watermark: calls=%d watermarkCalls=%d, want 1/2", calls, watermarkCalls)
		}
		second := slices.Collect(res2.Facts.All())
		if second[0].FactID != "f-1" || second[0].Payload[0] != '{' {
			t.Fatalf("caller mutation leaked into cache: %+v", second[0])
		}

		// Exact 30s boundary expires and reloads v2 even with unchanged watermark.
		current = current.Add(1 * time.Second)
		res3, err := store.LoadOriginCandidates(context.Background())
		if err != nil {
			t.Fatalf("call 3 error = %v", err)
		}
		third := slices.Collect(res3.Facts.All())
		if calls != 2 || !strings.Contains(third[0].Payload, `"v2"`) {
			t.Fatalf("call 3 at 30s boundary failed to refresh: calls=%d payload=%s", calls, third[0].Payload)
		}
	})

	t.Run("watermark_change_invalidates_cache_within_ttl_without_manual_invalidation", func(t *testing.T) {
		t.Parallel()
		observed := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		current := observed
		var mu sync.Mutex
		watermark := "0|"
		endpointFactID := ""
		endpointQueries := 0
		stubQ := &queryDispatchStub{
			fn: func(query string) db.Rows {
				mu.Lock()
				defer mu.Unlock()
				if strings.Contains(query, "AS watermark") {
					return &stubRows{data: [][]any{{watermark}}}
				}
				endpointQueries++
				if endpointFactID == "" {
					return &stubRows{}
				}
				return &stubRows{
					data: [][]any{
						{endpointFactID, "aws:1:us-east-1:cloudfront", "gen-1", "aws_resource", []byte(`{"resource_type":"aws_cloudfront_distribution"}`), observed},
					},
				}
			},
		}
		store := NewOriginCandidateStore(stubQ)
		store.now = func() time.Time { return current }

		// T=0s: empty snapshot cached.
		res1, err := store.LoadOriginCandidates(context.Background())
		if err != nil {
			t.Fatalf("call 1 error = %v", err)
		}
		if res1.Facts.Len() != 0 {
			t.Fatalf("call 1 len(Facts) = %d, want 0", res1.Facts.Len())
		}

		// T=2s: AWS commits on another pod; NO InvalidateCache() is called.
		current = current.Add(2 * time.Second)
		mu.Lock()
		watermark = "1|aws:1:us-east-1:cloudfront=gen-1@2026-12-07T12:00:02.000000Z"
		endpointFactID = "f-aws-committed-at-2s"
		mu.Unlock()

		// T=3s: Cloudflare wakes up and must observe the committed AWS origin immediately.
		current = current.Add(1 * time.Second)
		res2, err := store.LoadOriginCandidates(context.Background())
		if err != nil {
			t.Fatalf("call 2 error = %v", err)
		}
		second := slices.Collect(res2.Facts.All())
		if len(second) != 1 || second[0].FactID != "f-aws-committed-at-2s" {
			t.Fatalf("stale cache returned after cross-scope commit without InvalidateCache: got %+v", second)
		}
		if endpointQueries != 2 {
			t.Fatalf("endpointQueries = %d, want 2", endpointQueries)
		}

		// T=4s: Watermark unchanged -> steady-state cache hit (endpointQueries stays 2).
		current = current.Add(1 * time.Second)
		res3, err := store.LoadOriginCandidates(context.Background())
		if err != nil {
			t.Fatalf("call 3 error = %v", err)
		}
		third := slices.Collect(res3.Facts.All())
		if len(third) != 1 || third[0].FactID != "f-aws-committed-at-2s" || endpointQueries != 2 {
			t.Fatalf("steady-state watermark hit failed: facts=%+v endpointQueries=%d", third, endpointQueries)
		}

		// Empty watermark result must fail closed instead of silently returning stale cache.
		emptyWMStore := NewOriginCandidateStore(&queryDispatchStub{
			fn: func(_ string) db.Rows { return &stubRows{} },
		})
		if _, err := emptyWMStore.LoadOriginCandidates(context.Background()); err == nil {
			t.Fatal("empty watermark row must return an error")
		}
	})

	t.Run("custom_ttl_negative_bypass_limit_keying_invalidation_and_canceled_ctx", func(t *testing.T) {
		t.Parallel()
		observed := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
		current := observed
		calls := 0
		watermarkCalls := 0
		stubQ := &queryDispatchStub{
			fn: func(query string) db.Rows {
				if strings.Contains(query, "AS watermark") {
					watermarkCalls++
					return &stubRows{data: [][]any{{"1|aws:1:us-east-1:cloudfront=g-1@2026-12-07T13:00:00.000000Z"}}}
				}
				calls++
				return &stubRows{
					data: [][]any{
						{"f-cf", "aws:1:us-east-1:cloudfront", "g-1", "aws_resource", []byte(`{"resource_type":"aws_cloudfront_distribution"}`), observed},
					},
				}
			},
		}
		// Zero CacheTTL struct literal defaults to DefaultOriginCandidateCacheTTL, custom 5s overrides.
		store := &OriginCandidateStore{
			DB:       stubQ,
			CacheTTL: 5 * time.Second,
			now:      func() time.Time { return current },
		}
		if _, err := store.LoadOriginCandidates(context.Background()); err != nil {
			t.Fatalf("call 1 error = %v", err)
		}
		current = current.Add(4 * time.Second)
		if _, err := store.LoadOriginCandidates(context.Background()); err != nil {
			t.Fatalf("call 2 error = %v", err)
		}
		if calls != 1 {
			t.Fatalf("4s cache hit check: calls=%d, want 1", calls)
		}

		// Distinct MaxRows must use separate cache keys, never returning stale limit snapshots.
		store.MaxRows = 1
		if _, err := store.LoadOriginCandidates(context.Background()); err != nil {
			t.Fatalf("distinct MaxRows=1 error = %v", err)
		}
		if calls != 2 {
			t.Fatalf("distinct MaxRows=1 shared MaxRows=Default cache: calls=%d, want 2", calls)
		}

		// InvalidateCache forces immediate miss even within TTL.
		store.InvalidateCache()
		if _, err := store.LoadOriginCandidates(context.Background()); err != nil {
			t.Fatalf("post-InvalidateCache error = %v", err)
		}
		if calls != 3 {
			t.Fatalf("post-InvalidateCache did not requery DB: calls=%d, want 3", calls)
		}

		// Canceled context must fail closed BEFORE reading cache or querying DB.
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := store.LoadOriginCandidates(canceledCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled ctx err = %v, want context.Canceled", err)
		}
		if calls != 3 {
			t.Fatalf("canceled ctx queried DB: calls=%d, want 3", calls)
		}

		// CacheTTL < 0 bypasses cache AND skips the watermark query completely.
		watermarkBeforeBypass := watermarkCalls
		store.CacheTTL = -1
		for i := 0; i < 3; i++ {
			if _, err := store.LoadOriginCandidates(context.Background()); err != nil {
				t.Fatalf("uncached iter %d error = %v", i, err)
			}
		}
		if calls != 6 || watermarkCalls != watermarkBeforeBypass {
			t.Fatalf("CacheTTL=-1 calls=%d watermarkCalls=%d, want 6/%d", calls, watermarkCalls, watermarkBeforeBypass)
		}
	})

	t.Run("invalidate_blocks_inflight_store_and_concurrent_access_is_race_clean", func(t *testing.T) {
		t.Parallel()
		bq := &blockingFirstQueryer{
			started: make(chan struct{}),
			release: make(chan struct{}),
		}
		store := NewOriginCandidateStore(bq)
		errCh := make(chan error, 1)
		go func() {
			_, err := store.LoadOriginCandidates(context.Background())
			errCh <- err
		}()
		<-bq.started
		store.InvalidateCache()
		close(bq.release)
		if err := <-errCh; err != nil {
			t.Fatalf("inflight load error = %v", err)
		}

		// Because InvalidateCache ran while call 1 was in flight, call 2 must query fresh.
		if _, err := store.LoadOriginCandidates(context.Background()); err != nil {
			t.Fatalf("post-inflight-invalidation call error = %v", err)
		}
		bq.mu.Lock()
		gotCalls := bq.calls
		bq.mu.Unlock()
		if gotCalls != 2 {
			t.Fatalf("inflight call repopulated invalidated cache: calls=%d, want 2", gotCalls)
		}

		// Exercise concurrent readers + invalidation under -race.
		var wg sync.WaitGroup
		for w := 0; w < 8; w++ {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for i := 0; i < 10; i++ {
					res, err := store.LoadOriginCandidates(context.Background())
					if err != nil {
						t.Errorf("concurrent reader %d error = %v", worker, err)
						return
					}
					if mine := slices.Collect(res.Facts.All()); len(mine) > 0 {
						mine[0].Payload = "Z"
					}
					if worker == 0 && i%3 == 0 {
						store.InvalidateCache()
					}
				}
			}(w)
		}
		wg.Wait()
	})
}

type queryDispatchStub struct {
	fn func(query string) db.Rows
}

func (q *queryDispatchStub) QueryContext(_ context.Context, query string, _ ...any) (db.Rows, error) {
	return q.fn(query), nil
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
