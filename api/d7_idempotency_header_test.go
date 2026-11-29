// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// d7IdempotencyKeyHeader is the optional key carrier core reads on the
// four admin-four mutations since eshu-hq/eshu#11783 (core merge
// 1b0fb89a56). Core alone judges it; dest only forwards it.
const d7IdempotencyKeyHeader = "Idempotency-Key"

// d7HeaderCore is a stub core that records how many requests it saw
// and the request headers of the last one.
type d7HeaderCore struct {
	mu     sync.Mutex
	hits   int
	header http.Header
}

// handler drains the request body, records a clone of the request
// headers under the mutex, and answers 200.
func (c *d7HeaderCore) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		c.mu.Lock()
		c.hits++
		c.header = r.Header.Clone()
		c.mu.Unlock()
		_, _ = io.WriteString(w, `{"status":"accepted"}`)
	})
}

// seen returns the hit count and the last request headers.
func (c *d7HeaderCore) seen() (int, http.Header) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.header
}

// TestD7Native_IdempotencyKeyHeaderReachesCore pins that the optional
// Idempotency-Key header reaches core exactly as the client sent it on
// all four write-through routes, through the full handler chain (auth,
// instrumentation, the admin mutation terminal, and the relay):
//
//   - one value arrives as that value, with no trim and no case change;
//   - an omitted header stays absent core-side, never an empty value,
//     so core runs the request keyless as the client asked;
//   - a blank value stays present and blank, so core answers its 400
//     instead of running a silent keyless request;
//   - repeated values stay repeated and in order, so core answers its
//     400 instead of dest picking one.
//
// Key judgment (format, ledger claim, replay, 409s, audit) is core's.
// Every case must show exactly one upstream hit and the relayed 200.
func TestD7Native_IdempotencyKeyHeaderReachesCore(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		send []string // nil: the client omits the header
	}{
		{"present once", []string{"K-534_a.B~1"}},
		{"omitted stays absent", nil},
		{"blank stays present and blank", []string{""}},
		{"repeated stays repeated", []string{"k-1", "k-2"}},
	}
	for _, route := range d7NativeCases {
		for _, tc := range cases {
			t.Run(route.name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()

				core := &d7HeaderCore{}
				upstream := newLingerServer(t, core.handler())
				defer upstream.Close()
				handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)

				req := authedRequest(route.method, route.path)
				req.Body = io.NopCloser(strings.NewReader(`{}`))
				for _, value := range tc.send {
					req.Header.Add(d7IdempotencyKeyHeader, value)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				hits, got := core.seen()
				if hits != 1 {
					t.Fatalf("upstream hits = %d, want exactly 1", hits)
				}
				values, present := got[d7IdempotencyKeyHeader]
				switch {
				case tc.send == nil && present:
					t.Errorf("upstream %s = %q, want the header absent (not empty)", d7IdempotencyKeyHeader, values)
				case tc.send != nil && !slices.Equal(values, tc.send):
					t.Errorf("upstream %s = %q (present %v), want %q as sent", d7IdempotencyKeyHeader, values, present, tc.send)
				}
				if rec.Code != http.StatusOK {
					t.Errorf("status = %d, want relayed 200", rec.Code)
				}
			})
		}
	}
}
