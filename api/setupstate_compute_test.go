// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// G1 #195 RED tests: the flag-ON setup-state lane must serve the
// public 200 from the wired store over the consumer port
// (setupNeededPort) with zero core-origin calls on the production
// client path (counting transport) and the ON-lane closure must show
// no reachable forwardToCore/core-fetch sink in the route census.
//
// RED state: serveSetupStateRouted does not exist yet, so the
// flag-ON legs still core-fetch: the zero-core test observes the
// fetch attempt and the census walk cannot resolve the closure.
// Both fail until GREEN.

// setupStateFakeStore is the in-memory store behind the #195 proof:
// it satisfies the wired field type
// (coreserve.AuthProviderStore) AND the consumer port
// (SetupNeeded) the ON lane asserts. Every successful seal read
// records one finished postgresql/read span named
// "auth setup state read" through the request context — the same
// evidence the production store files — so the P-READ span
// assertions can only pass on the store path.
type setupStateFakeStore struct {
	mu     sync.Mutex
	calls  int
	needed bool
	err    error
}

func seededSetupStateStore(needed bool) *setupStateFakeStore {
	return &setupStateFakeStore{needed: needed}
}

func (f *setupStateFakeStore) ListLoginProviders(_ context.Context, _ string) ([]coreserve.AuthProviderItem, error) {
	return []coreserve.AuthProviderItem{}, nil
}

func (f *setupStateFakeStore) SetupNeeded(ctx context.Context) (bool, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "auth setup state read"})
	return f.needed, nil
}

func (f *setupStateFakeStore) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// setupErrStore is a failing seal reader: every seal read fails,
// proving the lane fails closed with zero core contact and span
// silence on the failure path.
type setupErrStore struct{ err error }

func (s *setupErrStore) ListLoginProviders(_ context.Context, _ string) ([]coreserve.AuthProviderItem, error) {
	return []coreserve.AuthProviderItem{}, nil
}

func (s *setupErrStore) SetupNeeded(_ context.Context) (bool, error) {
	return false, s.err
}

// decodeSetupStateBody decodes one setup-state 200 body to the seal
// bit and the bootstrap mode echo it carries.
func decodeSetupStateBody(t *testing.T, raw []byte) (bool, string) {
	t.Helper()
	var decoded struct {
		NeedsSetup    bool   `json:"needs_setup"`
		BootstrapMode string `json:"bootstrap_mode"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode setup-state body %q: %v", raw, err)
	}
	return decoded.NeedsSetup, decoded.BootstrapMode
}

// TestSetupStateCompute_ZeroCore is the #195 acceptance RED: flag ON
// with a wired store must answer the setup-state 200 from the store
// — needs_setup=true AND needs_setup=false legs, each with exactly
// one store span — with zero core-origin calls on the production
// client path. Against core.invalid the legacy fetch cannot succeed,
// so any core contact fails this test two ways (status and
// counter). No Cache-Control rides either the 200 or any lane
// answer: the seal must not be cached.
func TestSetupStateCompute_ZeroCore(t *testing.T) {
	t.Parallel()

	for _, want := range []bool{true, false} {
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		store := seededSetupStateStore(want)
		srv.WithAuthCompute(true).WithAuthProviderStore(store).WithBootstrapMode("generated")

		rec := &RecordingStoreSpans{}
		h := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusOK {
			t.Fatalf("want=%v: flag-ON setup-state status = %d, want 200 from the local store", want, recorder.Code)
		}
		if got, mode := decodeSetupStateBody(t, recorder.Body.Bytes()); got != want || mode != "generated" {
			t.Fatalf("want=%v: state = (%v, %q), want (%v, %q)", want, got, mode, want, "generated")
		}
		counter.AssertZero(t, "flag-ON setup-state (zero-core violation)")
		AssertStoreSpans(t, rec, []StoreSpanExpectation{
			{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1},
		})
		spans := rec.Snapshot()
		if len(spans) != 1 || spans[0].Name != "auth setup state read" {
			t.Fatalf("want=%v: store span name = %v, want exactly one %q", want, spans, "auth setup state read")
		}
		if got := recorder.Header().Get("Cache-Control"); got != "" {
			t.Fatalf("want=%v: Cache-Control = %q, want absent (the seal is never cached)", want, got)
		}
		if got := store.Calls(); got != 1 {
			t.Fatalf("want=%v: store calls = %d, want exactly 1 seal read", want, got)
		}
	}
}

// TestSetupStateCompute_CensusNoCorePath is the route-census RED:
// the flag-ON lane closure (Server.serveSetupStateLocal) must reach
// no forwardToCore/core-fetch sink — on BOTH the exact pattern and
// the trailing-slash twin, since both retarget to the routed
// handler. The RED stub cannot resolve that closure, so the walk
// reports the miss. It fails until GREEN.
func TestSetupStateCompute_CensusNoCorePath(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/auth/setup-state", Handler: "Server.serveSetupStateLocal", Credential: "public"},
		{Pattern: "GET /api/v0/auth/setup-state/", Handler: "Server.serveSetupStateLocal", Credential: "public"},
	})
}

// TestSetupStateCompute_N4Proof runs the #449 harness itself on the
// flag-ON lane: the P-READ success proves zero core-origin calls on
// the production client path with the postgresql/read span, and the
// public route answers identically for foreign credentials (no gate
// to deny through — the route is pre-auth by design).
func TestSetupStateCompute_N4Proof(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(true).WithAuthProviderStore(seededSetupStateStore(true)).WithBootstrapMode("generated")

	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name:         "flag-ON success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: "/api/v0/auth/setup-state", Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1},
			},
		},
	})

	// Public route: a wrong-key caller gets the same 200 with zero
	// core contact — there is no gate to deny through.
	before := counter.Calls()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
	req.Header.Set("Authorization", "Bearer [REDACTED]")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("wrong-key flag-ON status = %d, want the public 200", recorder.Code)
	}
	if got, _ := decodeSetupStateBody(t, recorder.Body.Bytes()); !got {
		t.Fatalf("wrong-key flag-ON body = %q, want the stored open bit", recorder.Body.String())
	}
	if delta := counter.Calls() - before; delta != 0 {
		t.Fatalf("wrong-key flag-ON core calls = %d, want 0", delta)
	}
}

// TestSetupStateCompute_NilCoreFailsClosed pins the unconfigured-
// origin leg under the flag: a nil core answers the permanent local
// 503 before the store is even consulted — zero store, span, and
// core contact.
func TestSetupStateCompute_NilCoreFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer("", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	store := seededSetupStateStore(true)
	srv.WithAuthCompute(true).WithAuthProviderStore(store).WithBootstrapMode("generated")

	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil))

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

// TestSetupStateCompute_BootstrapModeFromEnv pins the mode loader:
// empty reads as the generated default, the three closed values
// pass through verbatim and case-sensitively, and anything else
// refuses the boot.
func TestSetupStateCompute_BootstrapModeFromEnv(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		value string
		want  string
		ok    bool
	}{
		{"", "generated", true},
		{"generated", "generated", true},
		{"sso-only", "sso-only", true},
		{"disabled", "disabled", true},
		{"Generated", "", false},
		{"TRUE", "", false},
		{"bogus", "", false},
		{" generated", "generated", true},
	} {
		got, err := BootstrapModeFromEnv(func(string) string { return tc.value })
		if tc.ok && err != nil {
			t.Errorf("BootstrapModeFromEnv(%q) error = %v, want %q", tc.value, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("BootstrapModeFromEnv(%q) = %q, want a boot refusal", tc.value, got)
		}
		if tc.ok && got != tc.want {
			t.Errorf("BootstrapModeFromEnv(%q) = %q, want %q", tc.value, got, tc.want)
		}
	}
}

// TestSetupStateCompute_BootstrapModeNilGetenvReadsProcessEnv covers
// the nil-getenv default leg: with the variable unset in the
// process, the loader falls back to os.Getenv and returns the
// generated default. Not parallel: it mutates process env.
func TestSetupStateCompute_BootstrapModeNilGetenvReadsProcessEnv(t *testing.T) {
	t.Setenv(BootstrapModeEnvVar, "")
	got, err := BootstrapModeFromEnv(nil)
	if err != nil {
		t.Fatalf("BootstrapModeFromEnv(nil) with unset env = %v, want no error", err)
	}
	if got != "generated" {
		t.Fatalf("BootstrapModeFromEnv(nil) with unset env = %q, want the generated default", got)
	}
}

// TestSetupStateCompute_BootstrapModeDefaultsEmpty pins the dark
// default: a fresh server carries the zero mode, and the OFF lane
// never emits it — the mode only reaches the wire through the
// flag-ON lane the binary wires at boot.
func TestSetupStateCompute_BootstrapModeDefaultsEmpty(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	if srv.bootstrapMode != "" {
		t.Fatalf("fresh Server.bootstrapMode = %q, want empty (zero value, wired only at boot)", srv.bootstrapMode)
	}
}
