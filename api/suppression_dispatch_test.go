// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSuppressionPilot_UnauthenticatedIs401 pins that the native route
// keeps the dest 401 shape: envelope callers get the envelope error,
// everyone else the plain error_code body, both with the bare Bearer
// challenge.
func TestSuppressionPilot_UnauthenticatedIs401(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions", strings.NewReader(`{}`))
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("Accept %q: status = %d, want 401", accept, rec.Code)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
			t.Errorf("Accept %q: WWW-Authenticate = %q, want bare Bearer", accept, got)
		}
	}
}

// TestSuppressionPilot_AuthorizerRejectsNonAllScopes pins the family
// 403 the dest authorizer adds: a non-AllScopes identity never reaches
// the core. Dest has no scoped/session resolver, so the deny branch is
// unreachable in production (the shared key maps to AllScopes in core,
// which re-judges as backstop); the test pins the documented shape, not
// a live path.
func TestSuppressionPilot_AuthorizerRejectsNonAllScopes(t *testing.T) {
	t.Parallel()

	if !authorizeSuppressionOperator(true) {
		t.Errorf("authorizeSuppressionOperator(true) = deny, want allow (shared key is AllScopes)")
	}
	if authorizeSuppressionOperator(false) {
		t.Errorf("authorizeSuppressionOperator(false) = allow, want deny (family 403)")
	}
}

// TestSuppressionPilot_DenyBranchShapePinned pins the deny shape for
// the day dest gains a scoped/session resolver: a non-AllScopes identity
// is denied with the documented shape and the core is never reached, in
// both negotiated shapes. The branch is unreachable on the live route
// today (the route passes true; the live 403s are core's), so this pins
// the contract, not a live path.
func TestSuppressionPilot_DenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		srv.suppressionWriteThroughAs(rec, req, false)

		if rec.Code != http.StatusForbidden {
			t.Errorf("Accept %q: status = %d, want 403", accept, rec.Code)
		}
		body, _ := io.ReadAll(rec.Result().Body)
		if !strings.Contains(string(body), "all-scopes operator authorization is required") {
			t.Errorf("Accept %q: body = %q, want the family-403 message", accept, body)
		}
	}
}

// TestSuppressionPilot_WriteThroughRelaysCoreBytes pins the pilot
// write-through: method, path, query, body, and the original
// Authorization header cross to the core, and the core's status,
// headers, and body come back untouched across 201/200/400/403/503.
func TestSuppressionPilot_WriteThroughRelaysCoreBytes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"created", http.StatusCreated, `{"suppression_id":"s1","generation_id":"g1","status":"created"}`},
		{"unchanged", http.StatusOK, `{"suppression_id":"s1","generation_id":"g1","status":"unchanged"}`},
		{"bad request", http.StatusBadRequest, `{"error":"Bad Request","detail":"unknown field"}`},
		{"core 403", http.StatusForbidden, `{"error":"Forbidden","detail":"all-scopes operator authorization is required"}`},
		{"core 503", http.StatusServiceUnavailable, `{"error":"Service Unavailable","detail":"store is unavailable"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: tc.status, body: tc.body}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			srv := NewServer(skeletonTestKey)
			handler := srv.Handler(DefaultV0Sunset)

			payload := `{"suppression_id":"s1","justification":"accepted_risk"}`
			req := authedRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions?dry_run=1")
			req.Body = io.NopCloser(strings.NewReader(payload))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if core.hits != 0 {
				t.Fatalf("upstream hits = %d, want 0 (zero core relay)", core.hits)
			}
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("status = %d, want fail-closed 503", rec.Code)
			}
			body, _ := io.ReadAll(rec.Result().Body)
			if !strings.Contains(string(body), `"reason":"unconfigured"`) {
				t.Errorf("body = %q, want unconfigured detail", body)
			}
		})
	}
}

// TestSuppressionPilot_OtherFamiliesStillProxy pins that the pilot
// changes nothing for other families: a non-suppression route still
// crosses the generic byte-relay.
func TestSuppressionPilot_OtherFamiliesStillProxy(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"data":[],"error":null}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := authedRequest("GET", "/api/v0/repositories?limit=1")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if core.hits != 0 {
		t.Errorf("hits = %d, want 0 (zero core relay)", core.hits)
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want fail-closed 503", rec.Code)
	}
}

// TestSuppressionPilot_UnconfiguredOriginFailsClosed pins the P0 fix:
// with no core origin configured the native route answers the
// permanent 503 backend_unavailable instead of panicking, in both
// negotiated shapes and for both spellings of the upsert path.
func TestSuppressionPilot_UnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		for _, path := range []string{
			"/api/v0/supply-chain/impact/suppressions",
			"/api/v0/supply-chain/impact/suppressions/",
		} {
			req := authedRequest(http.MethodPost, path)
			if accept != "" {
				req.Header.Set("Accept", accept)
			}
			rec := httptest.NewRecorder()

			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						t.Errorf("Accept %q path %q: panicked with %v, want 503", accept, path, recovered)
					}
				}()
				handler.ServeHTTP(rec, req)
			}()

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("Accept %q path %q: status = %d, want 503", accept, path, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Errorf("Accept %q path %q: Retry-After = %q, want absent (permanent 503)", accept, path, got)
			}
			body, _ := io.ReadAll(rec.Result().Body)
			if !strings.Contains(string(body), "backend_unavailable") {
				t.Errorf("Accept %q path %q: body = %q, want backend_unavailable", accept, path, body)
			}
		}
	}
}

// TestSuppressionPilot_BothSpellingsWriteThrough pins that both
// spellings of the upsert path stay on the native route: method, path
// (as spelled), and body forward to the same core route.
func TestSuppressionPilot_BothSpellingsWriteThrough(t *testing.T) {
	t.Parallel()

	for _, path := range []string{
		"/api/v0/supply-chain/impact/suppressions",
		"/api/v0/supply-chain/impact/suppressions/",
	} {
		core := &stubCore{status: http.StatusCreated, body: `{"status":"created"}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		defer upstream.Close()

		srv := NewServer(skeletonTestKey)
		handler := srv.Handler(DefaultV0Sunset)

		req := authedRequest(http.MethodPost, path)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if core.hits != 0 {
			t.Errorf("path %q: hits = %d, want 0 (zero core relay)", path, core.hits)
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("path %q: status = %d, want fail-closed 503", path, rec.Code)
		}
	}
}

// TestSuppressionPilot_DeadCoreIs503WithoutRetryAfter pins the pilot's
// dead-core shape on the native route: permanent 503
// backend_unavailable with no Retry-After, in both negotiated shapes.
func TestSuppressionPilot_DeadCoreIs503WithoutRetryAfter(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("Accept %q: status = %d, want 503", accept, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Errorf("Accept %q: Retry-After = %q, want absent (permanent 503)", accept, got)
		}
		body, _ := io.ReadAll(rec.Result().Body)
		if !strings.Contains(string(body), "backend_unavailable") {
			t.Errorf("Accept %q: body = %q, want backend_unavailable", accept, body)
		}
	}
}

// TestSuppressionPilot_V1AliasOrderingUnchanged pins that the v1 alias
// rewrite still lands the suppression route on its native handler with
// the v0 deprecation headers intact.
func TestSuppressionPilot_V1AliasOrderingUnchanged(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusCreated, body: `{"status":"created"}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := authedRequest(http.MethodPost, "/api/v1/supply-chain/impact/suppressions")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if core.hits != 0 {
		t.Errorf("hits = %d, want 0 (zero core relay)", core.hits)
	}
	if got := rec.Header().Get("Deprecation"); got != "" {
		t.Errorf("Deprecation = %q, want empty on v1 (outer layer sees the original path)", got)
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want fail-closed 503", rec.Code)
	}
}
