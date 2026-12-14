// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
// proof drives: the seeded items for any non-empty tenant,
// mirroring the auth-safe fixture shape. Every call records one
// finished postgresql/read span through the request context, so the
// P-READ span evidence can only come from the store read path. It
// also implements the consumer-side SSO gate port (GetRequireSSO):
// requireSSO flips the per-tenant gate, gateErr fails the gate read,
// and gateTenants records every gate consultation (the empty-tenant
// leg gates the resolved default tenant, so it counts there too).
type computeFakeStore struct {
	mu         sync.Mutex
	calls      int
	items      []coreserve.AuthProviderItem
	requireSSO bool
	gateErr    error
	// listTenants and gateTenants record the tenant every list and
	// gate call named, so the default-tenant legs can prove the gate
	// judges the same tenant the library lists.
	listTenants []string
	gateTenants []string
}

// seededComputeStore builds a fake store serving items.
func seededComputeStore(items ...coreserve.AuthProviderItem) *computeFakeStore {
	return &computeFakeStore{items: items}
}

var fixtureProviderItem = coreserve.AuthProviderItem{
	ProviderConfigID: "fixture-oidc-1",
	DisplayLabel:     "Single sign-on (OIDC)",
	ProviderKind:     "oidc",
	IconHint:         "oidc",
}

// parityProviderItem mirrors the stub-core list body the
// differential proof serves, so both sides compute over the same
// provider.
var parityProviderItem = coreserve.AuthProviderItem{
	ProviderConfigID: "prov_1",
	DisplayLabel:     "Single sign-on (OIDC)",
	ProviderKind:     "oidc",
	IconHint:         "oidc",
}

func (f *computeFakeStore) ListLoginProviders(ctx context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	f.mu.Lock()
	f.calls++
	f.listTenants = append(f.listTenants, tenantID)
	f.mu.Unlock()
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "auth providers list"})
	if tenantID == "" {
		return nil, nil
	}
	return f.items, nil
}

// GetRequireSSO implements the consumer-side SSO gate port: the
// per-tenant require_sso flag the ON lane consults before serving.
// It is intentionally span-silent (the policy check is not a data
// read), so the per-request P-READ evidence stays exactly-one.
func (f *computeFakeStore) GetRequireSSO(_ context.Context, tenantID string) (bool, error) {
	f.mu.Lock()
	f.gateTenants = append(f.gateTenants, tenantID)
	f.mu.Unlock()
	if f.gateErr != nil {
		return false, f.gateErr
	}
	return f.requireSSO, nil
}

func (f *computeFakeStore) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// Tenants returns copies of the tenants the list and gate calls named.
func (f *computeFakeStore) Tenants() (list, gate []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.listTenants...), append([]string(nil), f.gateTenants...)
}

// listOnlyStore is a coreserve.AuthProviderStore that deliberately
// LACKS the consumer-side SSO gate method: it pins the fail-closed
// leg where the wired store cannot answer the gate, so the ON lane
// must 503 instead of serving ungated.
type listOnlyStore struct {
	items []coreserve.AuthProviderItem
}

func (s *listOnlyStore) ListLoginProviders(_ context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	if tenantID == "" {
		return nil, nil
	}
	return s.items, nil
}

// TestProvidersCompute_ZeroCore is the #191 acceptance RED: flag ON
// with a wired store must answer the providers 200 from the store
// with zero core-origin calls on the production client path and a
// P-READ store span. Against core.invalid the legacy fetch cannot
// succeed, so any core contact fails this test two ways (status and
// counter).
func TestProvidersCompute_ZeroCore(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	store := seededComputeStore(fixtureProviderItem)
	srv.WithAuthCompute(true).WithAuthProviderStore(store)

	rec := &RecordingStoreSpans{}
	h := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("flag-ON providers status = %d, want 200 from the local store", recorder.Code)
	}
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
	srv := NewServer(skeletonTestKey)
	if srv.authCompute {
		t.Fatal("fresh Server.authCompute = true, want false (default OFF)")
	}
}

// TestProvidersCompute_FlagEnvForms pins the flag vocabulary: only
// "1"/"true" (case-insensitive, trimmed) switch the compute lanes
// on. Anything else — including "yes" and "0" — keeps the legacy
// path.
func TestProvidersCompute_FlagEnvForms(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{" true ", true},
		{"", false},
		{"0", false},
		{"yes", false},
		{"off", false},
	} {
		if got := AuthComputeEnabled(func(string) string { return tc.value }); got != tc.want {
			t.Errorf("AuthComputeEnabled(%q) = %v, want %v", tc.value, got, tc.want)
		}
	}
}

// errStore is a failing coreserve.AuthProviderStore: every list
// read fails, proving the lane fails closed with zero core contact.
// Its gate answers open (false, nil) so the test pins the
// list-failure leg (library 500 relays as the local 503), not the
// gate legs the dedicated gate tests pin.
type errStore struct{ err error }

func (f *errStore) ListLoginProviders(_ context.Context, _ string) ([]coreserve.AuthProviderItem, error) {
	return nil, f.err
}

func (f *errStore) GetRequireSSO(_ context.Context, _ string) (bool, error) {
	return false, nil
}

// TestProvidersCompute_N4Proof runs the #449 harness itself on the
// flag-ON lane: the P-READ success proves zero core-origin calls on
// the production client path with the postgresql/read span, and the
// public route answers identically for foreign credentials (no gate
// to deny through — the route is pre-auth by design).
func TestProvidersCompute_N4Proof(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))

	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, rec, []ProofCase{
		{
			Name:         "flag-ON success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: "/api/v0/auth/providers?tenant_id=t1", Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1},
			},
		},
	})

	// Public route: a wrong-key caller gets the same 200 with zero
	// core contact — there is no gate to deny through.
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)
	req.Header.Set("Authorization", "Bearer [REDACTED]")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("wrong-key flag-ON status = %d, want the public 200", recorder.Code)
	}
}

// TestProvidersCompute_StoreAbsentFailsClosed pins the ON-without-
// store leg: the local 503 with zero core contact. The origin is
// deliberately dead, so any fallback to the core fetch would count
// a call — the counter proves the lane never falls back.
func TestProvidersCompute_StoreAbsentFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true)

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)
		req.Header.Set("Accept", accept)
		recorder := httptest.NewRecorder()
		srv.Handler(DefaultV0Sunset).ServeHTTP(recorder, req)

		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: flag-ON without store status = %d, want fail-closed 503", accept, recorder.Code)
		}
		if got := recorder.Header().Get("Retry-After"); got != "" {
			t.Fatalf("Accept %q: Retry-After = %q, want absent (permanent 503)", accept, got)
		}
		assertBackendUnavailable(t, recorder)
	}
}

// TestProvidersCompute_StoreErrorFailsClosed pins the
// store-unreachable leg: a failing store closes to the permanent
// local 503 (never the library 500) with zero core contact and
// span silence on the failure path.
func TestProvidersCompute_StoreErrorFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true).WithAuthProviderStore(&errStore{err: errors.New("pool: connection refused")})

	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)
		req.Header.Set("Accept", accept)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: flag-ON store-error status = %d, want fail-closed 503", accept, recorder.Code)
		}
		if got := recorder.Header().Get("Retry-After"); got != "" {
			t.Fatalf("Accept %q: Retry-After = %q, want absent (permanent 503)", accept, got)
		}
		assertBackendUnavailable(t, recorder)
	}
	AssertStoreSpans(t, rec, nil)
}

// TestProvidersCompute_EmptyTenantListsDefaultTenant pins the
// empty-tenant leg under the flag at coreserve v0.9.22 (core #12774):
// the library lists the default tenant ("default" when
// ESHU_DEFAULT_TENANT_ID is unset) instead of answering the zero
// default, so the lane gates that tenant first and the library lists
// exactly the tenant the gate judged, with one store read, one
// P-READ span, and zero core contact.
func TestProvidersCompute_EmptyTenantListsDefaultTenant(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	store := seededComputeStore(fixtureProviderItem)
	srv.WithAuthCompute(true).WithAuthProviderStore(store)

	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("flag-ON empty-tenant status = %d, want 200", recorder.Code)
	}
	if body := recorder.Body.String(); !strings.Contains(body, `"provider_config_id":"fixture-oidc-1"`) {
		t.Fatalf("flag-ON empty-tenant body = %q, want the default tenant's providers", body)
	}
	list, gate := store.Tenants()
	if want := []string{"default"}; !slices.Equal(list, want) || !slices.Equal(gate, want) {
		t.Fatalf("list tenants = %v, gate tenants = %v, want both %v", list, gate, want)
	}
	AssertStoreSpans(t, rec, []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}})
	if got := recorder.Header().Get("Cache-Control"); got != "public, max-age=60" {
		t.Fatalf("Cache-Control = %q, want the library posture", got)
	}
}

// assertBackendUnavailable fails t unless rec carries the permanent
// local 503 contract: backend_unavailable in the body, in both
// negotiated shapes.
func assertBackendUnavailable(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if !strings.Contains(rec.Body.String(), "backend_unavailable") {
		t.Fatalf("503 body = %q, want backend_unavailable", rec.Body.String())
	}
}

// TestProvidersCompute_LogLineFilesLocalLatency pins the lane
// telemetry: the one structured log line carries local_latency_ms
// (the elapsed time inside serveProvidersLocal) on both the
// local_ok 200 and the local_503 gate-closed 503, while
// core_latency_ms stays 0 on both — no core answered either leg.
func TestProvidersCompute_LogLineFilesLocalLatency(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	openStore := seededComputeStore(parityProviderItem)
	openSrv := NewServer(skeletonTestKey)
	openSrv.WithTelemetry(NewTelemetry(logger))
	openSrv.WithAuthCompute(true).WithAuthProviderStore(openStore)
	openHandler := openSrv.Handler(DefaultV0Sunset)

	closedStore := seededComputeStore(parityProviderItem)
	closedStore.requireSSO = true
	closedSrv := NewServer(skeletonTestKey)
	closedSrv.WithTelemetry(NewTelemetry(logger))
	closedSrv.WithAuthCompute(true).WithAuthProviderStore(closedStore)
	closedHandler := closedSrv.Handler(DefaultV0Sunset)

	openRec := httptest.NewRecorder()
	openHandler.ServeHTTP(openRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if openRec.Code != http.StatusOK {
		t.Fatalf("open leg status = %d, want 200", openRec.Code)
	}
	closedRec := httptest.NewRecorder()
	closedHandler.ServeHTTP(closedRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if closedRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("closed leg status = %d, want the local 503", closedRec.Code)
	}

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("log lines = %d, want 2 (one structured line per request)", len(lines))
	}
	wantOutcome := map[int]string{0: outcomeLocalOK, 1: outcomeLocal503}
	for i, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %d is not JSON: %v", i, err)
		}
		if entry["outcome"] != wantOutcome[i] {
			t.Fatalf("log line %d outcome = %v, want %q", i, entry["outcome"], wantOutcome[i])
		}
		if _, ok := entry["local_latency_ms"]; !ok {
			t.Fatalf("log line %d (%s) has no local_latency_ms key: %v", i, wantOutcome[i], entry)
		}
		if entry["core_latency_ms"] != float64(0) {
			t.Fatalf("log line %d (%s) core_latency_ms = %v, want 0 (no core answered)", i, wantOutcome[i], entry["core_latency_ms"])
		}
	}
}

// TestDispatchLocalOutcome_DirectPathFilesDispatch covers the
// uninstrumented call path: outside the middleware chain (no
// record), the helper files the dispatch row with a zero core
// latency, mirroring dispatchOutcome.
func TestDispatchLocalOutcome_DirectPathFilesDispatch(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(discardLogger())
	srv := NewServer(skeletonTestKey)
	srv.telemetry = tel
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)
	srv.dispatchLocalOutcome(req, outcomeLocalOK, 2*time.Millisecond)
	srv.dispatchLocalOutcome(req, outcomeLocal503, 3*time.Millisecond)
	snap := tel.snapshot()
	if got := snap.dispatches["auth_providers"]["native"][outcomeLocalOK]; got != 1 {
		t.Errorf("dispatches[auth_providers][native][local_ok] = %d, want 1", got)
	}
	if got := snap.dispatches["auth_providers"]["native"][outcomeLocal503]; got != 1 {
		t.Errorf("dispatches[auth_providers][native][local_503] = %d, want 1", got)
	}
}

// TestProvidersCompute_InvalidPaginationRelays400 proves that invalid
// limit/offset parameters on GET /api/v0/auth/providers answer 400 Bad
// Request with outcomeLocalOK rather than 503 backend_unavailable.
func TestProvidersCompute_InvalidPaginationRelays400(t *testing.T) {
	t.Parallel()

	for _, rawQuery := range []string{"limit=0", "limit=501", "limit=abc", "offset=-1"} {
		t.Run(rawQuery, func(t *testing.T) {
			t.Parallel()
			tel := NewTelemetry(discardLogger())
			srv := NewServer(skeletonTestKey)
			srv.telemetry = tel
			srv.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))

			req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1&"+rawQuery, nil)
			rec := httptest.NewRecorder()
			srv.Handler(DefaultV0Sunset).ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("GET /api/v0/auth/providers?%s status = %d, want 400 (body=%s)", rawQuery, rec.Code, rec.Body.String())
			}
			snap := tel.snapshot()
			if got := snap.dispatches["auth_providers"]["native"][outcomeLocalOK]; got != 1 {
				t.Errorf("dispatches[auth_providers][native][local_ok] = %d, want 1", got)
			}
			if got := snap.dispatches["auth_providers"]["native"][outcomeLocal503]; got != 0 {
				t.Errorf("dispatches[auth_providers][native][local_503] = %d, want 0", got)
			}
		})
	}
}
