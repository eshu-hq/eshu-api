// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestRouter_DisallowedMethodReturns405WithAllow guards eshu#13683:
// disallowed HTTP methods on registered /api/v0/* (and /api/v1/*) routes must
// return 405 Method Not Allowed with an exact sorted Allow header and
// consistent JSON error payload instead of falling through to 503
// backend_unavailable (reason: unconfigured). Unregistered non-/api paths stay
// 404, unregistered /api/* paths stay on the fail-closed fallback without an
// Allow header, and unauthenticated requests stay 401.
func TestRouter_DisallowedMethodReturns405WithAllow(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	cases := []struct {
		name      string
		method    string
		target    string
		accept    string
		wantAllow string
	}{
		{
			name:      "GET on POST-only code complexity",
			method:    http.MethodGet,
			target:    "/api/v0/code/complexity",
			wantAllow: "POST",
		},
		{
			name:      "HEAD on POST-only code complexity",
			method:    http.MethodHead,
			target:    "/api/v0/code/complexity",
			wantAllow: "POST",
		},
		{
			name:      "GET on POST-only code complexity trailing slash",
			method:    http.MethodGet,
			target:    "/api/v0/code/complexity/",
			wantAllow: "POST",
		},
		{
			name:      "DELETE on GET-only repositories",
			method:    http.MethodDelete,
			target:    "/api/v0/repositories",
			wantAllow: "GET, HEAD",
		},
		{
			name:      "PUT on GET-only index-status",
			method:    http.MethodPut,
			target:    "/api/v0/index-status",
			wantAllow: "GET, HEAD",
		},
		{
			name:      "POST on GET-only cloud resources summary",
			method:    http.MethodPost,
			target:    "/api/v0/cloud/resources/summary",
			wantAllow: "GET, HEAD",
		},
		{
			name:      "DELETE on parameterized deployed-infrastructure",
			method:    http.MethodDelete,
			target:    "/api/v0/repositories/repo-1/deployed-infrastructure",
			wantAllow: "GET, HEAD",
		},
		{
			name:      "PUT on multi-method parameterized provider-configs",
			method:    http.MethodPut,
			target:    "/api/v0/auth/admin/provider-configs/cfg-1",
			wantAllow: "GET, HEAD, POST",
		},
		{
			name:      "PUT on multi-method browser-session sorts Allow",
			method:    http.MethodPut,
			target:    "/api/v0/auth/browser-session",
			wantAllow: "DELETE, GET, HEAD, POST",
		},
		{
			name:      "v1 alias rewrite returns 405 with Allow",
			method:    http.MethodGet,
			target:    "/api/v1/code/complexity",
			wantAllow: "POST",
		},
		{
			name:      "envelope negotiation returns 405 envelope with Allow",
			method:    http.MethodGet,
			target:    "/api/v0/code/complexity",
			accept:    EnvelopeMIME,
			wantAllow: "POST",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			req := authedRequest(tc.method, tc.target)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s status = %d (%s), want 405", tc.method, tc.target, rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Allow"); got != tc.wantAllow {
				t.Fatalf("%s %s Allow = %q, want %q", tc.method, tc.target, got, tc.wantAllow)
			}
			var decoded map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
				t.Fatalf("%s %s decode body %q: %v", tc.method, tc.target, rec.Body.String(), err)
			}
			if tc.accept == EnvelopeMIME {
				errSection, ok := decoded["error"].(map[string]any)
				if !ok || errSection["code"] != "method_not_allowed" {
					t.Fatalf("%s %s envelope error = %v, want code=method_not_allowed", tc.method, tc.target, decoded["error"])
				}
			} else if decoded["error_code"] != "method_not_allowed" {
				t.Fatalf("%s %s error_code = %v, want method_not_allowed", tc.method, tc.target, decoded["error_code"])
			}
		})
	}

	t.Run("unauthenticated disallowed method stays 401", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/code/complexity", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != "" {
			t.Fatalf("Allow = %q on 401, want empty", got)
		}
	})

	t.Run("unregistered non-api path stays 404", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, "/unknown/path"))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != "" {
			t.Fatalf("Allow = %q on 404, want empty", got)
		}
	})

	t.Run("unregistered api paths and deeper subpaths do not falsely 405", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			method string
			path   string
		}{
			{http.MethodGet, "/api/v0/completely-unregistered-path"},
			{http.MethodDelete, "/api/v0/code/complexity/unknown-subpath"},
			{http.MethodPost, "/api/v0/cloud/resources/summary/"},
		} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, authedRequest(tc.method, tc.path))
			if rec.Code == http.StatusMethodNotAllowed {
				t.Fatalf("%s %s returned 405 (Allow=%q), want non-405 for unregistered path", tc.method, tc.path, rec.Header().Get("Allow"))
			}
			if got := rec.Header().Get("Allow"); got != "" {
				t.Fatalf("%s %s set Allow=%q on unregistered path", tc.method, tc.path, got)
			}
		}
	})

	t.Run("allowed method on unconfigured route still reaches lane 503", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v0/code/complexity"))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != "" {
			t.Fatalf("Allow = %q on 503, want empty", got)
		}
	})
}

// TestRouter_DisallowedMethodTelemetry pins the /api/ fallback telemetry
// contract documented in docs/reference/telemetry.md: a 405 Method Not
// Allowed response on a registered path records via="relay" with
// outcome="local_ok" (and status class 4xx), whereas an unmounted /api/
// path records via="relay" with outcome="local_503".
func TestRouter_DisallowedMethodTelemetry(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(discardLogger())
	srv := NewServer(skeletonTestKey)
	srv.telemetry = tel
	handler := srv.Handler(DefaultV0Sunset)

	rec405 := httptest.NewRecorder()
	handler.ServeHTTP(rec405, authedRequest(http.MethodGet, "/api/v0/code/complexity"))
	if rec405.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/v0/code/complexity status = %d, want 405", rec405.Code)
	}
	if got := rec405.Header().Get("Allow"); got != http.MethodPost {
		t.Fatalf("Allow = %q, want POST", got)
	}

	rec503 := httptest.NewRecorder()
	handler.ServeHTTP(rec503, authedRequest(http.MethodGet, "/api/v0/completely-unregistered-path"))
	if rec503.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/v0/completely-unregistered-path status = %d, want 503", rec503.Code)
	}

	snap := tel.snapshot()
	if got := snap.dispatches["code_scan"][viaFallback][outcomeLocalOK]; got != 1 {
		t.Errorf("dispatches[code_scan][relay][local_ok] = %d, want 1", got)
	}
	if got := snap.dispatches["code_scan"][viaFallback][outcomeLocal503]; got != 0 {
		t.Errorf("dispatches[code_scan][relay][local_503] = %d, want 0", got)
	}
	if got := snap.requests["code_scan"]["4xx"]; got != 1 {
		t.Errorf("requests[code_scan][4xx] = %d, want 1", got)
	}
	if got := snap.dispatches["other"][viaFallback][outcomeLocal503]; got != 1 {
		t.Errorf("dispatches[other][relay][local_503] = %d, want 1", got)
	}
	if got := snap.dispatches["other"][viaFallback][outcomeLocalOK]; got != 0 {
		t.Errorf("dispatches[other][relay][local_ok] = %d, want 0", got)
	}
}
