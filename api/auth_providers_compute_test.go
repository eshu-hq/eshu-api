// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// G1 #191 RED tests: the flag-ON providers lane must serve the
// pinned library answer from the wired store with zero core-origin
// calls on the production s.httpClient path (counting transport —
// the DefaultTransport-only guard is INSUFFICIENT here, per the
// N4 harness contract) and the ON-lane closure must show no
// reachable forwardToCore/core-fetch sink in the route census.
//
// RED state: serveProvidersLocal still delegates to the legacy
// core fetch, so the zero-core test observes the fetch attempt and
// the census walk reaches the fetch sinks. Both fail until GREEN.

// computeFakeStore is the in-memory coreserve.AuthProviderStore the
// RED/GREEN proof drives: one OIDC provider for any non-empty
// tenant, mirroring the auth-safe fixture shape. Every call records
// one finished postgresql/read span through the request context, so
// the P-READ span evidence can only come from the store read path.
type computeFakeStore struct {
	mu    sync.Mutex
	calls int
}

func (f *computeFakeStore) ListLoginProviders(ctx context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "auth providers list"})
	if tenantID == "" {
		return nil, nil
	}
	return []coreserve.AuthProviderItem{{
		ProviderConfigID: "fixture-oidc-1",
		DisplayLabel:     "Single sign-on (OIDC)",
		ProviderKind:     "oidc",
		IconHint:         "oidc",
	}}, nil
}

func (f *computeFakeStore) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// TestProvidersCompute_ZeroCore is the #191 acceptance RED: flag ON
// with a wired store must answer the providers 200 from the store
// with zero core-origin calls on the production client path and a
// P-READ store span. Against core.invalid the legacy fetch cannot
// succeed, so any core contact fails this test two ways (status and
// counter).
func TestProvidersCompute_ZeroCore(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	store := &computeFakeStore{}
	srv.WithAuthCompute(true).WithAuthProviderStore(store)

	rec := &RecordingStoreSpans{}
	h := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("flag-ON providers status = %d, want 200 from the local store", recorder.Code)
	}
	counter.AssertZero(t, "flag-ON providers (zero-core violation)")
	AssertStoreSpans(t, rec, []StoreSpanExpectation{
		{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1},
	})
}

// TestProvidersCompute_CensusNoCorePath is the route-census RED:
// the flag-ON lane closure (Server.serveProvidersLocal) must reach
// no forwardToCore/core-fetch sink. The RED stub delegates to the
// legacy fetch, so the walk reports the chain.
func TestProvidersCompute_CensusNoCorePath(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/auth/providers", Handler: "Server.serveProvidersLocal", Credential: "public"},
	})
}

// TestProvidersCompute_FlagDefaultsOff pins the dark-merge contract:
// a fresh server keeps the legacy path until the binary opts in,
// so nothing changes for operators that never set the flag.
func TestProvidersCompute_FlagDefaultsOff(t *testing.T) {
	t.Parallel()

	if AuthComputeEnabled(func(string) string { return "" }) {
		t.Fatal("AuthComputeEnabled with empty env = true, want false (default OFF)")
	}
	srv := NewServer("http://core.invalid", skeletonTestKey)
	if srv.authCompute {
		t.Fatal("fresh Server.authCompute = true, want false (default OFF)")
	}
}
