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
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// G1 #196 RED tests: the flag-ON sign-in-policy lane must serve the
// public 200 from the wired store over the consumer port
// (publicSignInPolicyReader) with zero core-origin calls on the
// production s.httpClient path (counting transport — the
// DefaultTransport-only guard is INSUFFICIENT here, per the N4
// harness contract) and the ON-lane closure must show no reachable
// forwardToCore/core-fetch sink in the route census.
//
// RED state: servePublicSignInPolicyRouted does not exist yet, so
// the flag-ON legs still core-fetch: the zero-core test observes the
// fetch attempt and the census walk cannot resolve the ON closure.
// Both fail until GREEN.

// signInPolicyFakeStore is the in-memory store behind the #196
// proof: it satisfies the wired field type
// (coreserve.AuthProviderStore) AND the consumer port
// (GetPublicRequireSSO) the ON lane asserts. flags maps a tenant to
// its require_sso bit; a tenant absent from the map reads as the
// core no-row default (false, nil error). err fails the public
// read. Every successful public read records one finished
// postgresql/read span named "auth sign-in policy read" through the
// request context — the same evidence the production store files —
// so the P-READ span assertions can only pass on the store path.
type signInPolicyFakeStore struct {
	mu    sync.Mutex
	calls int
	flags map[string]bool
	err   error
}

func seededSignInPolicyStore(flags map[string]bool) *signInPolicyFakeStore {
	return &signInPolicyFakeStore{flags: flags}
}

func (f *signInPolicyFakeStore) ListLoginProviders(_ context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	if tenantID == "" {
		return nil, nil
	}
	return []coreserve.AuthProviderItem{}, nil
}

func (f *signInPolicyFakeStore) GetPublicRequireSSO(ctx context.Context, tenantID string) (bool, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "auth sign-in policy read"})
	return f.flags[tenantID], nil
}

func (f *signInPolicyFakeStore) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// policyErrStore is a failing public reader: every policy read
// fails, proving the lane fails closed with zero core contact and
// span silence on the failure path.
type policyErrStore struct{ err error }

func (f *policyErrStore) ListLoginProviders(_ context.Context, _ string) ([]coreserve.AuthProviderItem, error) {
	return []coreserve.AuthProviderItem{}, nil
}

func (f *policyErrStore) GetPublicRequireSSO(_ context.Context, _ string) (bool, error) {
	return false, f.err
}

// decodeSignInPolicyBody decodes one sign-in-policy 200 body to the
// require_sso bit it carries.
func decodeSignInPolicyBody(t *testing.T, raw []byte) bool {
	t.Helper()
	var decoded struct {
		RequireSSO bool `json:"require_sso"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode sign-in-policy body %q: %v", raw, err)
	}
	return decoded.RequireSSO
}

// TestSignInPolicyCompute_ZeroCore is the #196 acceptance RED: flag
// ON with a wired store must answer the policy 200 from the store —
// require_sso=true AND require_sso=false legs, each with exactly
// one store span — with zero core-origin calls on the production
// client path. Against core.invalid the legacy fetch cannot
// succeed, so any core contact fails this test two ways (status and
// counter).
func TestSignInPolicyCompute_ZeroCore(t *testing.T) {
	t.Parallel()

	for _, want := range []bool{true, false} {
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		store := seededSignInPolicyStore(map[string]bool{"t1": want})
		srv.WithAuthCompute(true).WithAuthProviderStore(store)

		rec := &RecordingStoreSpans{}
		h := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusOK {
			t.Fatalf("want=%v: flag-ON sign-in-policy status = %d, want 200 from the local store", want, recorder.Code)
		}
		if got := decodeSignInPolicyBody(t, recorder.Body.Bytes()); got != want {
			t.Fatalf("want=%v: require_sso = %v, want %v", want, got, want)
		}
		counter.AssertZero(t, "flag-ON sign-in-policy (zero-core violation)")
		AssertStoreSpans(t, rec, []StoreSpanExpectation{
			{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1},
		})
		spans := rec.Snapshot()
		if len(spans) != 1 || spans[0].Name != "auth sign-in policy read" {
			t.Fatalf("want=%v: store span name = %v, want exactly one %q", want, spans, "auth sign-in policy read")
		}
		if got := recorder.Header().Get("Cache-Control"); got != "public, max-age=30" {
			t.Fatalf("want=%v: Cache-Control = %q, want the policy posture", want, got)
		}
	}
}

// TestSignInPolicyCompute_CensusNoCorePath is the route-census RED:
// the flag-ON lane closure (Server.servePublicSignInPolicyLocal)
// must reach no forwardToCore/core-fetch sink. The RED stub cannot
// resolve that closure, so the walk reports the miss. It fails
// until GREEN.
func TestSignInPolicyCompute_CensusNoCorePath(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/auth/sign-in-policy", Handler: "Server.servePublicSignInPolicyLocal", Credential: "public"},
	})
}

// TestSignInPolicyCompute_N4Proof runs the #449 harness itself on
// the flag-ON lane: the P-READ success proves zero core-origin calls
// on the production client path with the postgresql/read span, and
// the public route answers identically for foreign credentials (no
// gate to deny through — the route is pre-auth by design).
func TestSignInPolicyCompute_N4Proof(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(true).WithAuthProviderStore(seededSignInPolicyStore(map[string]bool{"t1": true}))

	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name:         "flag-ON success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: "/api/v0/auth/sign-in-policy?tenant_id=t1", Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1},
			},
		},
	})

	// Public route: a wrong-key caller gets the same 200 with zero
	// core contact — there is no gate to deny through.
	before := counter.Calls()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
	req.Header.Set("Authorization", "Bearer [REDACTED]")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("wrong-key flag-ON status = %d, want the public 200", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), `"require_sso":true`) {
		t.Fatalf("wrong-key flag-ON body = %q, want the stored true bit", recorder.Body.String())
	}
	if delta := counter.Calls() - before; delta != 0 {
		t.Fatalf("wrong-key flag-ON core calls = %d, want 0", delta)
	}
}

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

// TestSignInPolicyCompute_EmptyTenantZeroContact pins the
// empty-tenant leg under the flag: the 200 zero default
// (require_sso:false) with the policy Cache-Control posture and
// zero store, span, and core contact — in both Accept shapes,
// for a missing, empty, and whitespace tenant.
func TestSignInPolicyCompute_EmptyTenantZeroContact(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		for _, path := range []string{
			"/api/v0/auth/sign-in-policy",
			"/api/v0/auth/sign-in-policy?tenant_id=",
			"/api/v0/auth/sign-in-policy?tenant_id=%20%20",
		} {
			srv := NewServer("http://core.invalid", skeletonTestKey)
			counter := InstallCoreCallCounter(srv)
			store := seededSignInPolicyStore(map[string]bool{"t1": true})
			srv.WithAuthCompute(true).WithAuthProviderStore(store)

			rec := &RecordingStoreSpans{}
			handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", accept)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)

			if recorder.Code != http.StatusOK {
				t.Fatalf("Accept %q path %q: flag-ON empty-tenant status = %d, want 200", accept, path, recorder.Code)
			}
			if got := decodeSignInPolicyBody(t, recorder.Body.Bytes()); got {
				t.Fatalf("Accept %q path %q: require_sso = true, want the false zero default", accept, path)
			}
			if got := recorder.Header().Get("Cache-Control"); got != "public, max-age=30" {
				t.Fatalf("Accept %q path %q: Cache-Control = %q, want the policy posture", accept, path, got)
			}
			if got := store.Calls(); got != 0 {
				t.Fatalf("Accept %q path %q: store calls = %d, want 0 on the empty-tenant default", accept, path, got)
			}
			counter.AssertZero(t, "flag-ON empty tenant")
			AssertStoreSpans(t, rec, nil)
		}
	}
}

// TestSignInPolicyCompute_NilCoreFailsClosed pins the
// unconfigured-origin leg under the flag: a nil core answers the
// permanent local 503 before the store is even consulted — zero
// store, span, and core contact.
func TestSignInPolicyCompute_NilCoreFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer("", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	store := seededSignInPolicyStore(map[string]bool{"t1": true})
	srv.WithAuthCompute(true).WithAuthProviderStore(store)

	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil-core flag-ON status = %d, want the local 503", recorder.Code)
	}
	if got := store.Calls(); got != 0 {
		t.Fatalf("store calls = %d, want 0 (nil core closes before the store)", got)
	}
	counter.AssertZero(t, "nil-core flag-ON")
	AssertStoreSpans(t, rec, nil)
	assertBackendUnavailable(t, recorder)
}

// TestSignInPolicyCompute_LogLineFilesLocalLatency pins the lane
// telemetry: the one structured log line carries local_latency_ms
// (the elapsed time inside servePublicSignInPolicyLocal) on both
// the local_ok 200 and the local_503 store-error 503, while
// core_latency_ms stays 0 on both — no core answered either leg.
// Both lines file under the sign_in_policy family.
func TestSignInPolicyCompute_LogLineFilesLocalLatency(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	openStore := seededSignInPolicyStore(map[string]bool{"t1": false})
	openSrv := NewServer("http://core.invalid", skeletonTestKey)
	openSrv.WithTelemetry(NewTelemetry(logger))
	openSrv.WithAuthCompute(true).WithAuthProviderStore(openStore)
	openHandler := openSrv.Handler(DefaultV0Sunset)

	closedSrv := NewServer("http://core.invalid", skeletonTestKey)
	closedSrv.WithTelemetry(NewTelemetry(logger))
	closedSrv.WithAuthCompute(true).WithAuthProviderStore(&policyErrStore{err: errors.New("pool: connection refused")})
	closedHandler := closedSrv.Handler(DefaultV0Sunset)

	openRec := httptest.NewRecorder()
	openHandler.ServeHTTP(openRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil))
	if openRec.Code != http.StatusOK {
		t.Fatalf("open leg status = %d, want 200", openRec.Code)
	}
	closedRec := httptest.NewRecorder()
	closedHandler.ServeHTTP(closedRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil))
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
		if entry["family"] != "sign_in_policy" {
			t.Fatalf("log line %d (%s) family = %v, want sign_in_policy", i, wantOutcome[i], entry["family"])
		}
		if _, ok := entry["local_latency_ms"]; !ok {
			t.Fatalf("log line %d (%s) has no local_latency_ms key: %v", i, wantOutcome[i], entry)
		}
		if entry["core_latency_ms"] != float64(0) {
			t.Fatalf("log line %d (%s) core_latency_ms = %v, want 0 (no core answered)", i, wantOutcome[i], entry["core_latency_ms"])
		}
	}
}

// TestDispatchLocalOutcome_SignInPolicyDirectPathFiles covers the
// uninstrumented call path for the sign-in-policy lane: outside the
// middleware chain (no record), the helper files the dispatch row
// with a zero core latency, mirroring dispatchOutcome.
func TestDispatchLocalOutcome_SignInPolicyDirectPathFiles(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(discardLogger())
	srv := NewServer("http://core.invalid", skeletonTestKey)
	srv.telemetry = tel
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
	srv.dispatchLocalOutcome(req, outcomeLocalOK, 2*time.Millisecond)
	srv.dispatchLocalOutcome(req, outcomeLocal503, 3*time.Millisecond)
	snap := tel.snapshot()
	if got := snap.dispatches["sign_in_policy"]["native"][outcomeLocalOK]; got != 1 {
		t.Errorf("dispatches[sign_in_policy][native][local_ok] = %d, want 1", got)
	}
	if got := snap.dispatches["sign_in_policy"]["native"][outcomeLocal503]; got != 1 {
		t.Errorf("dispatches[sign_in_policy][native][local_503] = %d, want 1", got)
	}
}
