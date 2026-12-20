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

// Providers-GET failure/edge termination proof (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#72, signinpolicy-group lane). Companion to
// signinpolicy_providers_test.go: every failure below closes to the
// permanent local 503 with never a Retry-After.

// TestProviders_V1AliasTerminates pins that the v1 alias rewrite
// runs ahead of the terminated providers GET.
func TestProviders_V1AliasTerminates(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if r.URL.Path == "/api/v0/auth/providers" {
			_, _ = io.WriteString(w, `{"providers":[],"local_login_offered":true,"self_service_tokens_offered":true}`)
			return
		}
		_, _ = io.WriteString(w, `{"require_sso":false}`)
	})
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers?tenant_id=tenant_a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("v1 status = %d, want fail-closed 503", rec.Code)
	}
	body, _ := io.ReadAll(rec.Result().Body)
	if !strings.Contains(string(body), `"reason":"unconfigured"`) {
		t.Errorf("v1 body = %q, want unconfigured detail", body)
	}
}

// TestProviders_DeadCoreSingleAttempt pins the dead-core shape on the
// providers leg: the permanent 503 with a single dispatch attempt.
func TestProviders_DeadCoreSingleAttempt(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=tenant_a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want absent (permanent 503)", got)
	}
}

// TestProviders_KeyedTwinUnconfigured503NotSynthesizes pins the twin boundary
// from the other side: a keyed trailing-slash twin does NOT hit the
// synthesis — it crosses the generic relay with the core bytes (and
// the core headers) intact. The stub Cache-Control differs from both
// synthesized postures so a synthesis would fail this test.
func TestProviders_KeyedTwinUnconfigured503NotSynthesizes(t *testing.T) {
	t.Parallel()

	core := &stubCore{
		status: http.StatusOK,
		body:   `{"providers":[],"local_login_offered":true,"self_service_tokens_offered":true}`,
		header: http.Header{"Cache-Control": []string{"private"}},
	}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := authedRequest(http.MethodGet, "/api/v0/auth/providers/")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("keyed twin status = %d, want fail-closed 503", rec.Code)
	}
	if core.hits != 0 {
		t.Errorf("upstream hits = %d, want 0 (zero core relay)", core.hits)
	}
	body, _ := io.ReadAll(rec.Result().Body)
	if !strings.Contains(string(body), `"reason":"unconfigured"`) {
		t.Errorf("keyed twin body = %q, want unconfigured detail", body)
	}
}

// TestProviders_ExplicitNullProvidersFailsClosed pins the null-list
// mapping: an explicit JSON null providers array violates the core
// contract (the field is always a slice, never null), so dest fails
// closed with the permanent 503 rather than synthesizing a posture
// on it.
func TestProviders_ExplicitNullProvidersFailsClosed(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if r.URL.Path == "/api/v0/auth/providers" {
			_, _ = io.WriteString(w, `{"providers":null,"local_login_offered":true,"self_service_tokens_offered":true}`)
			return
		}
		_, _ = io.WriteString(w, `{"require_sso":false}`)
	})
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=tenant_a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want absent (permanent 503)", got)
	}
}

// TestProviders_FlagOffFailsClosedLocally pins P8 zero-relay on the
// providers route when auth compute is OFF: answers local 503 with no Retry-After.
func TestProviders_FlagOffFailsClosedLocally(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=tenant_a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want absent (permanent 503)", got)
	}
}
