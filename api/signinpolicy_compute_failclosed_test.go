// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// G1 #196 fail-closed legs: every ON-lane failure — unconfigured
// store, unreadable store, reader-less store — closes to the
// permanent local 503 with zero core contact, never a fallback,
// never a 200-false.

// TestSignInPolicyCompute_StoreAbsentFailsClosed pins the
// ON-without-store leg: the local 503 with zero core contact and
// span silence — in both Accept shapes, for a tenant leg AND for
// the empty tenant (an unconfigured lane never serves, not even
// the zero default). The origin is deliberately dead, so any
// fallback to the core fetch would count a call — the counter
// proves the lane never falls back.
func TestSignInPolicyCompute_StoreAbsentFailsClosed(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		for _, path := range []string{
			"/api/v0/auth/sign-in-policy?tenant_id=t1",
			"/api/v0/auth/sign-in-policy",
		} {
			srv := NewServer("http://core.invalid", skeletonTestKey)
			counter := InstallCoreCallCounter(srv)
			srv.WithAuthCompute(true)

			rec := &RecordingStoreSpans{}
			handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", accept)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)

			if recorder.Code != http.StatusServiceUnavailable {
				t.Fatalf("Accept %q path %q: flag-ON without store status = %d, want fail-closed 503", accept, path, recorder.Code)
			}
			if got := recorder.Header().Get("Retry-After"); got != "" {
				t.Fatalf("Accept %q path %q: Retry-After = %q, want absent (permanent 503)", accept, path, got)
			}
			if got := recorder.Header().Get("Cache-Control"); got != "" {
				t.Fatalf("Accept %q path %q: Cache-Control = %q, want absent on the 503", accept, path, got)
			}
			if strings.Contains(recorder.Body.String(), "require_sso") {
				t.Fatalf("Accept %q path %q: 503 body carries require_sso: %q", accept, path, recorder.Body.String())
			}
			counter.AssertZero(t, "flag-ON without store")
			AssertStoreSpans(t, rec, nil)
			assertBackendUnavailable(t, recorder)
		}
	}
}

// TestSignInPolicyCompute_StoreErrorFailsClosed pins the
// store-unreachable leg: a failing public read closes to the
// permanent local 503 (fail-closed — an accepted named divergence
// from the core fail-open default, which answers 200-false when its
// store read fails) with zero core contact, span silence, no
// Retry-After, no require_sso key, and no Cache-Control — in both
// Accept shapes. The canceled-context variant proves a caller
// cancel maps the same way, never to a 499 or a 200-false.
func TestSignInPolicyCompute_StoreErrorFailsClosed(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		srv.WithAuthCompute(true).WithAuthProviderStore(&policyErrStore{err: errors.New("pool: connection refused")})

		rec := &RecordingStoreSpans{}
		handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
		req.Header.Set("Accept", accept)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: flag-ON store-error status = %d, want fail-closed 503", accept, recorder.Code)
		}
		if got := recorder.Header().Get("Retry-After"); got != "" {
			t.Fatalf("Accept %q: Retry-After = %q, want absent (permanent 503)", accept, got)
		}
		if got := recorder.Header().Get("Cache-Control"); got != "" {
			t.Fatalf("Accept %q: Cache-Control = %q, want absent on the 503", accept, got)
		}
		if strings.Contains(recorder.Body.String(), "require_sso") {
			t.Fatalf("Accept %q: 503 body carries require_sso: %q (an error must never answer 200-false)", accept, recorder.Body.String())
		}
		counter.AssertZero(t, "flag-ON store-error")
		AssertStoreSpans(t, rec, nil)
		assertBackendUnavailable(t, recorder)
	}

	// Caller cancel closes the same way.
	srv := NewServer("http://core.invalid", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(true).WithAuthProviderStore(&policyErrStore{err: errors.New("pool: connection refused")})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil).WithContext(canceled)
	recorder := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(recorder, req)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("canceled-context status = %d, want the permanent local 503", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), "require_sso") {
		t.Fatalf("canceled-context body carries require_sso: %q", recorder.Body.String())
	}
	counter.AssertZero(t, "flag-ON canceled-context")
}

// TestSignInPolicyCompute_ReaderMissingFailsClosed pins the
// reader-less store leg: a wired store that cannot answer the
// consumer port (ListLoginProviders only, no GetPublicRequireSSO)
// must 503 on a tenant leg instead of serving unread — in both
// Accept shapes, with zero core contact and span silence. The
// empty tenant still answers the 200 zero default: the port
// assertion lives inside the non-empty branch, so a reader-less
// store plus an empty tenant stays 200-false with zero contact.
func TestSignInPolicyCompute_ReaderMissingFailsClosed(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		srv.WithAuthCompute(true).WithAuthProviderStore(&listOnlyStore{})

		rec := &RecordingStoreSpans{}
		handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
		req.Header.Set("Accept", accept)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: flag-ON reader-less store status = %d, want 503 (never serve unread)", accept, recorder.Code)
		}
		if got := recorder.Header().Get("Retry-After"); got != "" {
			t.Fatalf("Accept %q: Retry-After = %q, want absent (permanent 503)", accept, got)
		}
		counter.AssertZero(t, "flag-ON reader-less store")
		AssertStoreSpans(t, rec, nil)
		assertBackendUnavailable(t, recorder)
	}

	// Reader-less store plus empty tenant: still the 200 zero
	// default with zero core, store, and span contact.
	srv := NewServer("http://core.invalid", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(true).WithAuthProviderStore(&listOnlyStore{})
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("reader-less empty-tenant status = %d, want the 200 zero default", recorder.Code)
	}
	if got := decodeSignInPolicyBody(t, recorder.Body.Bytes()); got {
		t.Fatalf("reader-less empty-tenant require_sso = true, want false")
	}
	counter.AssertZero(t, "reader-less empty tenant")
	AssertStoreSpans(t, rec, nil)
}
