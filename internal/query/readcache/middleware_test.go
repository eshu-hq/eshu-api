// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package readcache

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestMiddlewareDisabledPassThrough(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v0/security/findings", func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	cfg := DefaultConfig()
	cfg.Enabled = false
	handler := Middleware(mux, mux, New(cfg, nil))

	for range 2 {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if rec.Header().Get("ETag") != "" {
			t.Fatalf("disabled cache unexpectedly set ETag %q", rec.Header().Get("ETag"))
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2 (pure pass-through)", calls.Load())
	}
}

func TestMiddlewareCacheHeaders304NoCacheNoStoreAndHeaderAllowlist(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v0/security/findings", func(w http.ResponseWriter, _ *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Eshu-Trace-Mode", "cached-ok")
		w.Header().Set("X-Eshu-Hop", "strip-me")
		w.Header().Set("Connection", "X-Eshu-Hop")
		w.Header().Set("X-Internal-Secret", "do-not-cache")
		w.Header().Set("Vary", "Origin")
		if n == 1 {
			_, _ = w.Write([]byte(`{"version":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"version":2}`))
	})

	cfg := DefaultConfig()
	cfg.TTL = 15 * time.Second
	cache := NewWithClock(cfg, nil, clock)
	handler := Middleware(mux, mux, cache)

	// 1. Cold miss.
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("miss status = %d, want 200", rec1.Code)
	}
	etag1 := rec1.Header().Get("ETag")
	if !strings.HasPrefix(etag1, `W/"`) {
		t.Fatalf("ETag = %q, want weak ETag", etag1)
	}
	if rec1.Header().Get("Age") != "" {
		t.Fatalf("miss Age = %q, want empty", rec1.Header().Get("Age"))
	}
	if got := rec1.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("miss Cache-Control = %q, want private, no-cache", got)
	}
	vary := rec1.Header().Get("Vary")
	for _, tok := range []string{"Origin", "Authorization", "Cookie", "Accept"} {
		if !strings.Contains(vary, tok) {
			t.Fatalf("Vary = %q, missing %q", vary, tok)
		}
	}

	// 2. Warm hit after 4s -> Age=4, private, no-cache, allowlisted headers only.
	advance(4 * time.Second)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil))
	if rec2.Code != http.StatusOK || rec2.Body.String() != `{"version":1}` {
		t.Fatalf("hit = (%d, %q), want (200, version 1)", rec2.Code, rec2.Body.String())
	}
	if rec2.Header().Get("Age") != "4" {
		t.Fatalf("hit Age = %q, want 4", rec2.Header().Get("Age"))
	}
	if rec2.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("hit Cache-Control = %q, want private, no-cache", rec2.Header().Get("Cache-Control"))
	}
	if rec2.Header().Get("X-Eshu-Trace-Mode") != "cached-ok" {
		t.Fatalf("hit X-Eshu-Trace-Mode = %q, want cached-ok", rec2.Header().Get("X-Eshu-Trace-Mode"))
	}
	if rec2.Header().Get("X-Eshu-Hop") != "" || rec2.Header().Get("X-Internal-Secret") != "" {
		t.Fatalf("hit leaked non-allowlisted headers: X-Eshu-Hop=%q X-Internal-Secret=%q",
			rec2.Header().Get("X-Eshu-Hop"), rec2.Header().Get("X-Internal-Secret"))
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	// 3. Matching If-None-Match -> 304 Not Modified with empty body.
	req304 := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil)
	req304.Header.Set("If-None-Match", etag1)
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req304)
	if rec3.Code != http.StatusNotModified || rec3.Body.Len() != 0 {
		t.Fatalf("304 = (%d, len=%d), want (304, len=0)", rec3.Code, rec3.Body.Len())
	}
	if rec3.Header().Get("ETag") != etag1 || rec3.Header().Get("Age") != "4" {
		t.Fatalf("304 headers ETag=%q Age=%q", rec3.Header().Get("ETag"), rec3.Header().Get("Age"))
	}

	// 4. Cache-Control: no-store bypasses read and does not overwrite cached version 1.
	reqNoStore := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil)
	reqNoStore.Header.Set("Cache-Control", "no-store")
	rec4 := httptest.NewRecorder()
	handler.ServeHTTP(rec4, reqNoStore)
	if rec4.Code != http.StatusOK || rec4.Body.String() != `{"version":2}` {
		t.Fatalf("no-store = (%d, %q), want (200, version 2)", rec4.Code, rec4.Body.String())
	}
	// Cache should still serve version 1.
	recCheck := httptest.NewRecorder()
	handler.ServeHTTP(recCheck, httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil))
	if recCheck.Body.String() != `{"version":1}` {
		t.Fatalf("no-store mutated cache: got %q, want version 1", recCheck.Body.String())
	}

	// 5. Cache-Control: no-cache (even with matching If-None-Match) bypasses read and repopulates cache.
	reqNoCache := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil)
	reqNoCache.Header.Set("Cache-Control", "no-cache")
	reqNoCache.Header.Set("If-None-Match", etag1)
	rec5 := httptest.NewRecorder()
	handler.ServeHTTP(rec5, reqNoCache)
	if rec5.Code != http.StatusOK || rec5.Body.String() != `{"version":2}` {
		t.Fatalf("no-cache = (%d, %q), want (200, version 2)", rec5.Code, rec5.Body.String())
	}
	// Subsequent normal GET now hits repopulated version 2.
	rec6 := httptest.NewRecorder()
	handler.ServeHTTP(rec6, httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil))
	if rec6.Body.String() != `{"version":2}` {
		t.Fatalf("after no-cache repopulate got %q, want version 2", rec6.Body.String())
	}

	// 6. Pragma: no-cache bypasses when Cache-Control is absent.
	beforeCalls := calls.Load()
	reqPragma := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings", nil)
	reqPragma.Header.Set("Pragma", "no-cache")
	rec7 := httptest.NewRecorder()
	handler.ServeHTTP(rec7, reqPragma)
	if calls.Load() != beforeCalls+1 {
		t.Fatalf("Pragma: no-cache did not bypass cache (calls=%d, want %d)", calls.Load(), beforeCalls+1)
	}
}

func TestMiddlewareFailClosedCacheability(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		setup     func(w http.ResponseWriter)
		wantCache bool
	}{
		{
			name: "200_json_cached",
			setup: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true}`))
			},
			wantCache: true,
		},
		{
			name: "200_envelope_plus_json_cached",
			setup: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", querycontract.EnvelopeMIMEType)
				_, _ = w.Write([]byte(`{"data":{}}`))
			},
			wantCache: true,
		},
		{
			name: "500_not_cached",
			setup: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"boom"}`))
			},
			wantCache: false,
		},
		{
			name: "404_not_cached",
			setup: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"missing"}`))
			},
			wantCache: false,
		},
		{
			name: "text_plain_not_cached",
			setup: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte("plain"))
			},
			wantCache: false,
		},
		{
			name: "set_cookie_not_cached",
			setup: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Add("Set-Cookie", "sid=secret; HttpOnly")
				_, _ = w.Write([]byte(`{"ok":true}`))
			},
			wantCache: false,
		},
		{
			name: "downstream_no_store_not_cached",
			setup: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "private, no-store")
				_, _ = w.Write([]byte(`{"ok":true}`))
			},
			wantCache: false,
		},
		{
			name: "oversized_not_cached",
			setup: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":"` + strings.Repeat("x", 100) + `"}`))
			},
			wantCache: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v0/cloud/resources", func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				tc.setup(w)
			})
			cfg := DefaultConfig()
			cfg.MaxEntryBytes = 64
			handler := Middleware(mux, mux, New(cfg, nil))

			for range 2 {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/cloud/resources", nil))
			}

			wantCalls := int32(2)
			if tc.wantCache {
				wantCalls = 1
			}
			if calls.Load() != wantCalls {
				t.Fatalf("calls = %d, want %d", calls.Load(), wantCalls)
			}
		})
	}
}

func TestMiddlewareSingleflightCoalescingAndTTLZero(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v0/cloud/resources/summary", func(w http.ResponseWriter, _ *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			close(started)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total":42}`))
	})

	cfg := DefaultConfig()
	cfg.TTL = 0 // singleflight-only mode
	cache := New(cfg, nil)
	handler := Middleware(mux, mux, cache)

	const callers = 6
	var wg sync.WaitGroup
	codes := make([]int, callers)
	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx > 0 {
				<-started
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/cloud/resources/summary", nil))
			codes[idx] = rec.Code
		}(i)
	}

	<-started
	time.Sleep(25 * time.Millisecond)
	close(release)
	wg.Wait()

	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("caller %d status = %d, want 200", i, code)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("concurrent calls = %d, want 1 (coalesced)", calls.Load())
	}

	// Because TTL == 0, a subsequent sequential call must hit backend again.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/cloud/resources/summary", nil))
	if calls.Load() != 2 {
		t.Fatalf("sequential call with TTL=0 calls = %d, want 2", calls.Load())
	}
}
