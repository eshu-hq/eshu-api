// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// stubCore records what the dispatch forwarded and answers a fixed
// response. One stub covers every route family: dispatch is a
// byte-for-byte relay, so families differ only in method, path, and
// body, all exercised below.
type stubCore struct {
	t          *testing.T
	status     int
	body       string
	header     http.Header
	hits       int
	lastMethod string
	lastPath   string
	lastQuery  string
	lastBody   string
	lastAccept string
	lastAuth   string
}

func (s *stubCore) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits++
		s.lastMethod = r.Method
		s.lastPath = r.URL.Path
		s.lastQuery = r.URL.RawQuery
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			s.t.Errorf("stub read body: %v", err)
		}
		s.lastBody = string(raw)
		s.lastAccept = r.Header.Get("Accept")
		s.lastAuth = r.Header.Get("Authorization")
		for key, values := range s.header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(s.status)
		_, _ = io.WriteString(w, s.body)
	})
}

// TestDispatch_UnauthenticatedFailsClosedLocally pins the auth gate ahead of
// dispatch: no credential means 401 before touching any local handler.
func TestDispatch_UnauthenticatedFailsClosedLocally(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest("GET", "/api/v0/repositories", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestDispatch_UnconfiguredAnswersLocal503 pins the catch-all dispatch error:
// an unconfigured route answers permanent 503 backend_unavailable with no
// Retry-After, in both wire shapes.
func TestDispatch_UnconfiguredAnswersLocal503(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{"", EnvelopeMIME} {
		req := authedRequest("GET", "/api/v0/repositories")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: status = %d, want 503", accept, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Errorf("Accept %q: Retry-After is set on the permanent 503", accept)
		}
		body, err := io.ReadAll(rec.Result().Body)
		if err != nil {
			t.Fatalf("Accept %q: read body: %v", accept, err)
		}
		if accept == "" {
			if !strings.Contains(string(body), `"backend_unavailable"`) {
				t.Errorf("plain body = %s, want backend_unavailable", body)
			}
			continue
		}
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Fatalf("Accept %q: decode body %q: %v", accept, body, err)
		}
		errSection, ok := decoded["error"].(map[string]any)
		if !ok || errSection["code"] != "backend_unavailable" {
			t.Errorf("Accept %q: envelope error = %v, want backend_unavailable", accept, decoded["error"])
		}
	}
}

// TestDispatch_UnconfiguredRoutesFailClosed pins fail-closed dispatch:
// authenticated unconfigured /api/* routes answer local permanent 503.
func TestDispatch_UnconfiguredRoutesFailClosed(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/api/v0/repositories", "/api/v1/repositories", "/api/v0/status/collectors"} {
		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest("GET", path))

		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("path %q: status = %d, want 503", path, rec.Code)
			continue
		}
		body, _ := io.ReadAll(rec.Result().Body)
		if !strings.Contains(string(body), `"backend_unavailable"`) {
			t.Errorf("path %q: body = %s, want backend_unavailable", path, body)
		}
		if rec.Result().Header.Get("Retry-After") != "" {
			t.Errorf("path %q: Retry-After is set on the permanent 503", path)
		}
	}
}

// TestDispatch_TimeoutMatchesReadContract pins the baseline dispatch
// budget constant (dispatchTimeout = 30s; paired with the retired 256*1024
// byte response budget).
func TestDispatch_TimeoutMatchesReadContract(t *testing.T) {
	t.Parallel()

	const wantDispatchTimeout = 30 * time.Second
	if dispatchTimeout != wantDispatchTimeout {
		t.Fatalf("dispatchTimeout = %v, want %v", dispatchTimeout, wantDispatchTimeout)
	}
}

// TestDispatch_CanceledContextFailsClosedLocally pins cancellation and
// unconfigured handling on the dispatch path: answers permanent local 503
// backend_unavailable with zero outbound HTTP attempts.
func TestDispatch_CanceledContextFailsClosedLocally(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{"native pre-cancel", http.MethodPost, "/api/v0/supply-chain/impact/suppressions"},
		{"catch-all pre-cancel", "GET", "/api/v0/repositories"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := NewServer(skeletonTestKey)
			handler := srv.Handler(DefaultV0Sunset)

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			req := authedRequest(tc.method, tc.path).WithContext(ctx)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("status = %d, want 503", rec.Code)
			}
			body, _ := io.ReadAll(rec.Result().Body)
			if !strings.Contains(string(body), "backend_unavailable") {
				t.Errorf("body = %q, want backend_unavailable", body)
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Errorf("Retry-After = %q, want absent (permanent 503)", got)
			}
		})
	}
}
