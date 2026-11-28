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

// G1 #195 fail-closed legs: every ON-lane failure — unconfigured
// store, unreadable store, reader-less store — closes to the
// permanent local 503 with zero core contact, never a fallback,
// never a 200, and never the seal keys on the wire.

// TestSetupStateCompute_StoreAbsentFailsClosed pins the
// ON-without-store leg: the local 503 with zero core contact and
// span silence — in both Accept shapes. The origin is deliberately
// dead, so any fallback to the core fetch would count a call — the
// counter proves the lane never falls back. No Cache-Control, no
// Retry-After, and neither seal key on the 503.
func TestSetupStateCompute_StoreAbsentFailsClosed(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		srv.WithAuthCompute(true).WithBootstrapMode("generated")

		rec := &RecordingStoreSpans{}
		handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
		req.Header.Set("Accept", accept)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: flag-ON without store status = %d, want fail-closed 503", accept, recorder.Code)
		}
		if got := recorder.Header().Get("Retry-After"); got != "" {
			t.Fatalf("Accept %q: Retry-After = %q, want absent (permanent 503)", accept, got)
		}
		if got := recorder.Header().Get("Cache-Control"); got != "" {
			t.Fatalf("Accept %q: Cache-Control = %q, want absent on the 503", accept, got)
		}
		for _, key := range []string{"needs_setup", "bootstrap_mode"} {
			if strings.Contains(recorder.Body.String(), key) {
				t.Fatalf("Accept %q: 503 body carries %s: %q", accept, key, recorder.Body.String())
			}
		}
		counter.AssertZero(t, "flag-ON without store")
		AssertStoreSpans(t, rec, nil)
		assertBackendUnavailable(t, recorder)
	}
}

// TestSetupStateCompute_StoreErrorFailsClosed pins the
// store-unreachable leg: a failing seal read closes to the
// permanent local 503 (fail-closed). Core handleState itself
// answers 500 on a store error, and the OFF lane maps that to 503,
// so the error status is not the divergence; the named divergence
// is dest-store outage, where OFF still answers 200 via core while
// ON answers 503. The leg runs with zero core contact, span
// silence, no Retry-After, neither seal key, and no Cache-Control,
// in both Accept shapes.
// The canceled-context variant proves a caller cancel maps the same
// way, never to a 499 or a 200.
func TestSetupStateCompute_StoreErrorFailsClosed(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		srv.WithAuthCompute(true).WithAuthProviderStore(&setupErrStore{err: errors.New("pool: connection refused")}).WithBootstrapMode("generated")

		rec := &RecordingStoreSpans{}
		handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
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
		for _, key := range []string{"needs_setup", "bootstrap_mode"} {
			if strings.Contains(recorder.Body.String(), key) {
				t.Fatalf("Accept %q: 503 body carries %s: %q (an error must never answer the seal shape)", accept, key, recorder.Body.String())
			}
		}
		counter.AssertZero(t, "flag-ON store-error")
		AssertStoreSpans(t, rec, nil)
		assertBackendUnavailable(t, recorder)
	}

	// Caller cancel closes the same way.
	srv := NewServer("http://core.invalid", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(true).WithAuthProviderStore(&setupErrStore{err: errors.New("pool: connection refused")}).WithBootstrapMode("generated")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil).WithContext(canceled)
	recorder := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(recorder, req)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("canceled-context status = %d, want the permanent local 503", recorder.Code)
	}
	for _, key := range []string{"needs_setup", "bootstrap_mode"} {
		if strings.Contains(recorder.Body.String(), key) {
			t.Fatalf("canceled-context body carries %s: %q", key, recorder.Body.String())
		}
	}
	counter.AssertZero(t, "flag-ON canceled-context")
}

// TestSetupStateCompute_ReaderMissingFailsClosed pins the
// reader-less store leg: a wired store that cannot answer the
// consumer port (ListLoginProviders only, no SetupNeeded) must 503
// instead of serving unread — in both Accept shapes, with zero core
// contact and span silence. There is no empty-default escape on
// this route: the seal has no zero default, so every leg asserts
// the port.
func TestSetupStateCompute_ReaderMissingFailsClosed(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		srv.WithAuthCompute(true).WithAuthProviderStore(&listOnlyStore{}).WithBootstrapMode("generated")

		rec := &RecordingStoreSpans{}
		handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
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
}

// TestSetupStateCompute_NilCoreParity pins the unconfigured origin
// in both modes: OFF (legacy fetch, no origin) and ON (local lane,
// nil-core guard) both answer the local 503 with the
// backend_unavailable code and zero core contact. A store outage
// would diverge (OFF 200-via-core vs ON 503) — the nil core does
// not: neither lane has anything to read from.
func TestSetupStateCompute_NilCoreParity(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		off := NewServer("", skeletonTestKey)
		offRec := httptest.NewRecorder()
		offReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
		offReq.Header.Set("Accept", accept)
		off.Handler(DefaultV0Sunset).ServeHTTP(offRec, offReq)

		on := NewServer("", skeletonTestKey)
		onCounter := InstallCoreCallCounter(on)
		on.WithAuthCompute(true).WithAuthProviderStore(seededSetupStateStore(true)).WithBootstrapMode("generated")
		onRec := httptest.NewRecorder()
		onReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
		onReq.Header.Set("Accept", accept)
		on.Handler(DefaultV0Sunset).ServeHTTP(onRec, onReq)

		if offRec.Code != http.StatusServiceUnavailable || onRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: OFF = %d, ON = %d, want both the local 503", accept, offRec.Code, onRec.Code)
		}
		assertBackendUnavailable(t, offRec)
		assertBackendUnavailable(t, onRec)
		onCounter.AssertZero(t, "ON nil-core")
	}
}
