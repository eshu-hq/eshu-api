// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// G1 #196 differential proof (Refs eshu-hq/eshu-api#196): flag-OFF
// (core fetch) vs flag-ON (store over the consumer port) parity
// legs, the fail-open boundary pin, the shared-flag providers
// interplay, the trailing-slash registration pin, the flag-OFF
// rollback rehearsal, and the perf leg.

// stubSignInPolicyCore serves the fixture core for the OFF legs and
// the differential proof: the canonical public sign-in-policy route
// with a caller-controlled body.
func stubSignInPolicyCore(tb testing.TB, policyBody string) *httptest.Server {
	tb.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, policyBody)
	})
	return newLingerServer(tb, mux)
}

// assertSignInPolicyCanonicalParity asserts the DifferentialParity
// canonical standard for one OFF/ON recorder pair: 200 on both
// lanes, bodies equal after JSON decoding, and equal Cache-Control
// and Content-Type. Raw-byte equality is not this route's contract:
// the ON lane synthesizes via json.Marshal over the dest-owned
// signInPolicy struct while the OFF lane synthesizes the same shape
// from the fetched port read — neither lane emits a byte-derived
// validator, so key order, escaping, and trailing whitespace are
// unobservable in JSON.
func assertSignInPolicyCanonicalParity(t *testing.T, leg string, offRec, onRec *httptest.ResponseRecorder) {
	t.Helper()
	if offRec.Code != http.StatusOK || onRec.Code != http.StatusOK {
		t.Fatalf("%s: OFF = %d, ON = %d, want both 200", leg, offRec.Code, onRec.Code)
	}
	var offBody, onBody map[string]any
	if err := json.Unmarshal(offRec.Body.Bytes(), &offBody); err != nil {
		t.Fatalf("%s: decode OFF body %q: %v", leg, offRec.Body.String(), err)
	}
	if err := json.Unmarshal(onRec.Body.Bytes(), &onBody); err != nil {
		t.Fatalf("%s: decode ON body %q: %v", leg, onRec.Body.String(), err)
	}
	if !reflect.DeepEqual(offBody, onBody) {
		t.Fatalf("%s decoded bodies differ:\nOFF: %v\nON:  %v", leg, offBody, onBody)
	}
	for _, header := range []string{"Cache-Control", "Content-Type"} {
		if offRec.Header().Get(header) != onRec.Header().Get(header) {
			t.Fatalf("%s %s differs: OFF %q vs ON %q", leg, header,
				offRec.Header().Get(header), onRec.Header().Get(header))
		}
	}
}

// signInPolicyOffOn builds the OFF (core fetch) and ON (local
// store) servers over the same policy bit: core answers policyBody
// for every fetch, the store answers storeVal for tenant t1 and the
// core no-row default (false) for every other tenant. The caller
// closes the returned core.
func signInPolicyOffOn(tb testing.TB, policyBody string, storeVal bool) (off, on *Server, core *httptest.Server) {
	tb.Helper()
	core = stubSignInPolicyCore(tb, policyBody)
	off = NewServer(core.URL, skeletonTestKey)
	on = NewServer("http://core.invalid", skeletonTestKey)
	on.WithAuthCompute(true).WithAuthProviderStore(seededSignInPolicyStore(map[string]bool{"t1": storeVal}))
	return off, on, core
}

// TestSignInPolicyCompute_DifferentialParity proves the flag changes
// nothing observable on the agreed legs: OFF (core fetch) and ON
// (store) answer the same decoded shape with the same Cache-Control
// and Content-Type for require_sso=true, require_sso=false, the
// no-row tenant (ON store misses the row, OFF core answers the
// no-row false), the missing tenant, the empty tenant, the
// whitespace tenant, and the v1 alias — in both Accept shapes.
func TestSignInPolicyCompute_DifferentialParity(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		for _, tc := range []struct {
			name       string
			policyBody string
			storeVal   bool
			path       string
		}{
			{"enabled", `{"require_sso":true}`, true, "/api/v0/auth/sign-in-policy?tenant_id=t1"},
			{"disabled", `{"require_sso":false}`, false, "/api/v0/auth/sign-in-policy?tenant_id=t1"},
			{"no-row", `{"require_sso":false}`, false, "/api/v0/auth/sign-in-policy?tenant_id=tenant_new"},
			{"missing-tenant", `{"require_sso":true}`, true, "/api/v0/auth/sign-in-policy"},
			{"empty-tenant", `{"require_sso":true}`, true, "/api/v0/auth/sign-in-policy?tenant_id="},
			// Whitespace models the core no-row default: the legacy
			// lane forwards the blank tenant and core answers its
			// default false for the unresolvable tenant, matching
			// the ON trimmed-empty zero default.
			{"whitespace-tenant", `{"require_sso":false}`, true, "/api/v0/auth/sign-in-policy?tenant_id=%20%20"},
			{"v1-alias", `{"require_sso":false}`, false, "/api/v1/auth/sign-in-policy?tenant_id=t1"},
		} {
			off, on, core := signInPolicyOffOn(t, tc.policyBody, tc.storeVal)
			defer core.Close()

			offRec := httptest.NewRecorder()
			offReq := httptest.NewRequest(http.MethodGet, tc.path, nil)
			offReq.Header.Set("Accept", accept)
			off.Handler(DefaultV0Sunset).ServeHTTP(offRec, offReq)

			onRec := httptest.NewRecorder()
			onReq := httptest.NewRequest(http.MethodGet, tc.path, nil)
			onReq.Header.Set("Accept", accept)
			on.Handler(DefaultV0Sunset).ServeHTTP(onRec, onReq)

			assertSignInPolicyCanonicalParity(t, accept+" "+tc.name, offRec, onRec)
		}
	}
}

// TestSignInPolicyCompute_FailOpenBoundary pins the accepted named
// divergence: when the policy read fails, OFF answers the core
// fail-open 200-false while ON fails closed to the permanent local
// 503 with never a require_sso key and never a Retry-After. Zero
// core contact on the ON leg.
func TestSignInPolicyCompute_FailOpenBoundary(t *testing.T) {
	t.Parallel()

	core := stubSignInPolicyCore(t, `{"require_sso":false}`)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey)
	offRec := httptest.NewRecorder()
	off.Handler(DefaultV0Sunset).ServeHTTP(offRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil))
	if offRec.Code != http.StatusOK {
		t.Fatalf("OFF store-outage status = %d, want the core fail-open 200", offRec.Code)
	}
	if got := decodeSignInPolicyBody(t, offRec.Body.Bytes()); got {
		t.Fatalf("OFF store-outage require_sso = true, want the fail-open false")
	}

	on := NewServer("http://core.invalid", skeletonTestKey)
	onCounter := InstallCoreCallCounter(on)
	on.WithAuthCompute(true).WithAuthProviderStore(&policyErrStore{err: errSignInPolicyFetch})
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		onRec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
		req.Header.Set("Accept", accept)
		on.Handler(DefaultV0Sunset).ServeHTTP(onRec, req)
		if onRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: ON store-error status = %d, want the fail-closed 503", accept, onRec.Code)
		}
		if got := onRec.Header().Get("Retry-After"); got != "" {
			t.Fatalf("Accept %q: Retry-After = %q, want absent (permanent 503)", accept, got)
		}
		if strings.Contains(onRec.Body.String(), "require_sso") {
			t.Fatalf("Accept %q: ON body carries require_sso: %q", accept, onRec.Body.String())
		}
		assertBackendUnavailable(t, onRec)
	}
	onCounter.AssertZero(t, "ON store-error")
}

// interplayStore is the two-lane fake behind the shared-flag
// interplay proof: the provider listing plus both require_sso
// readers (gate and public port) over one flag, so BOTH leaves run
// from the same server and the same store.
type interplayStore struct {
	requireSSO bool
}

func (s *interplayStore) ListLoginProviders(_ context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	if tenantID == "" {
		return nil, nil
	}
	return []coreserve.AuthProviderItem{parityProviderItem}, nil
}

func (s *interplayStore) GetRequireSSO(_ context.Context, _ string) (bool, error) {
	return s.requireSSO, nil
}

func (s *interplayStore) GetPublicRequireSSO(ctx context.Context, _ string) (bool, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "auth sign-in policy read"})
	return s.requireSSO, nil
}

// TestSignInPolicyCompute_SharedFlagProvidersInterplay pins BOTH
// leaves from the same server and the same store: on a gated
// (require_sso=true) tenant the providers lane answers the local
// 503 while the sign-in-policy lane answers 200-true (true is data,
// never denial); on an open tenant both answer 200. Zero core
// contact on every ON leg.
func TestSignInPolicyCompute_SharedFlagProvidersInterplay(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name            string
		requireSSO      bool
		wantProviders   int
		wantSignIn200   bool
		wantSignInValue bool
	}{
		{"gated", true, http.StatusServiceUnavailable, true, true},
		{"open", false, http.StatusOK, true, false},
	} {
		store := &interplayStore{requireSSO: tc.requireSSO}
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		srv.WithAuthCompute(true).WithAuthProviderStore(store)
		handler := srv.Handler(DefaultV0Sunset)

		providersRec := httptest.NewRecorder()
		handler.ServeHTTP(providersRec,
			httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
		if providersRec.Code != tc.wantProviders {
			t.Fatalf("%s: providers status = %d, want %d", tc.name, providersRec.Code, tc.wantProviders)
		}

		signInRec := httptest.NewRecorder()
		handler.ServeHTTP(signInRec,
			httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil))
		if signInRec.Code != http.StatusOK {
			t.Fatalf("%s: sign-in-policy status = %d, want 200 (true is data, never denial)", tc.name, signInRec.Code)
		}
		if got := decodeSignInPolicyBody(t, signInRec.Body.Bytes()); got != tc.wantSignInValue {
			t.Fatalf("%s: sign-in-policy require_sso = %v, want %v", tc.name, got, tc.wantSignInValue)
		}
		counter.AssertZero(t, tc.name+" interplay")
	}
}

// TestSignInPolicyCompute_TrailingSlashParity pins that the flag
// moves no registration: the trailing-slash twin stays on the
// generic relay in both modes (keyless 401 with zero core contact).
func TestSignInPolicyCompute_TrailingSlashParity(t *testing.T) {
	t.Parallel()

	core := stubSignInPolicyCore(t, `{"require_sso":false}`)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey)
	offCounter := InstallCoreCallCounter(off)
	on := NewServer(core.URL, skeletonTestKey)
	onCounter := InstallCoreCallCounter(on)
	on.WithAuthCompute(true).WithAuthProviderStore(seededSignInPolicyStore(map[string]bool{"t1": false}))

	for _, srv := range []struct {
		name    string
		handler http.Handler
		counter *CoreCallCounter
	}{
		{"OFF", off.Handler(DefaultV0Sunset), offCounter},
		{"ON", on.Handler(DefaultV0Sunset), onCounter},
	} {
		rec := httptest.NewRecorder()
		srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy/", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s trailing-slash keyless = %d, want the standing 401", srv.name, rec.Code)
		}
		srv.counter.AssertZero(t, srv.name+" trailing-slash keyless")
	}
}

// TestSignInPolicyCompute_NilCoreParity pins the unconfigured
// origin in both modes: OFF and ON both answer the local 503 with
// the backend_unavailable code and zero core contact.
func TestSignInPolicyCompute_NilCoreParity(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		off := NewServer("", skeletonTestKey)
		offRec := httptest.NewRecorder()
		offReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
		offReq.Header.Set("Accept", accept)
		off.Handler(DefaultV0Sunset).ServeHTTP(offRec, offReq)

		on := NewServer("", skeletonTestKey)
		onCounter := InstallCoreCallCounter(on)
		on.WithAuthCompute(true).WithAuthProviderStore(seededSignInPolicyStore(map[string]bool{"t1": true}))
		onRec := httptest.NewRecorder()
		onReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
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

// TestSignInPolicyCompute_FlagOffRollback rehearses the rollback:
// with the flag explicitly OFF and a store wired, the route still
// core-fetches (exactly 1 outbound call, the legacy shape — the
// providers leaf fetches 2, this leaf fetches 1) and answers the
// legacy bytes. The flag is the only switch; unsetting it restores
// the pre-leaf behavior bit for bit.
func TestSignInPolicyCompute_FlagOffRollback(t *testing.T) {
	t.Parallel()

	core := stubSignInPolicyCore(t, `{"require_sso":true}`)
	defer core.Close()

	srv := NewServer(core.URL, skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(false).WithAuthProviderStore(seededSignInPolicyStore(map[string]bool{"t1": false}))

	recorder := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(recorder,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("flag-OFF status = %d, want the legacy 200", recorder.Code)
	}
	if got := counter.Calls(); got != 1 {
		t.Fatalf("flag-OFF core calls = %d, want exactly 1 (the legacy single fetch)", got)
	}
	if got := decodeSignInPolicyBody(t, recorder.Body.Bytes()); !got {
		t.Fatalf("flag-OFF require_sso = false, want the fetched true bit")
	}

	// Empty tenant under OFF: zero core contact, the legacy zero
	// default.
	before := counter.Calls()
	bareRec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(bareRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy", nil))
	if bareRec.Code != http.StatusOK {
		t.Fatalf("flag-OFF empty-tenant status = %d, want 200", bareRec.Code)
	}
	if delta := counter.Calls() - before; delta != 0 {
		t.Fatalf("flag-OFF empty-tenant core calls = %d, want 0", delta)
	}
}

// TestSignInPolicyCompute_LocalVsFetchEvidence records the ruling's
// perf leg as evidence only (NON-GATE): the in-process store answer
// versus the single core fetch it replaces. Medians over 50
// localhost iterations ride t.Logf for the record; the comparison
// never fails the suite — shared-host timing is not a correctness
// signal, and the structural margin (no socket) is proven by
// construction, not by a bound. The per-iteration 200 assertions
// stay: every measured sample must be a successful answer on both
// legs.
func TestSignInPolicyCompute_LocalVsFetchEvidence(t *testing.T) {
	core := stubSignInPolicyCore(t, `{"require_sso":false}`)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := NewServer("http://core.invalid", skeletonTestKey)
	onSrv.WithAuthCompute(true).WithAuthProviderStore(seededSignInPolicyStore(map[string]bool{"t1": false}))
	on := onSrv.Handler(DefaultV0Sunset)

	const iters = 50
	offTimes, onTimes := make([]time.Duration, 0, iters), make([]time.Duration, 0, iters)
	for i := 0; i < iters; i++ {
		start := time.Now()
		rec := httptest.NewRecorder()
		off.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("OFF iter %d status = %d, want 200", i, rec.Code)
		}
		offTimes = append(offTimes, time.Since(start))

		start = time.Now()
		rec = httptest.NewRecorder()
		on.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("ON iter %d status = %d, want 200", i, rec.Code)
		}
		onTimes = append(onTimes, time.Since(start))
	}
	median := func(ds []time.Duration) time.Duration {
		sorted := append([]time.Duration(nil), ds...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		return sorted[len(sorted)/2]
	}
	offMed, onMed := median(offTimes), median(onTimes)
	t.Logf("sign-in-policy perf: OFF (core fetch) median %s vs ON (local compute) median %s over %d iters", offMed, onMed, iters)
}

// BenchmarkSignInPolicyCompute measures the sign-in-policy ON/OFF
// legs per the OIDC-pair termination latency shape
// (api/oidc_latency_test.go): the same stub core the differential
// proof drives, the full production chain on both legs, bare
// per-iteration clones. Evidence only — the comparison never gates.
func BenchmarkSignInPolicyCompute(b *testing.B) {
	core := stubSignInPolicyCore(b, `{"require_sso":false}`)
	b.Cleanup(core.Close)

	off := NewServer(core.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := NewServer("http://core.invalid", skeletonTestKey)
	onSrv.WithAuthCompute(true).WithAuthProviderStore(seededSignInPolicyStore(map[string]bool{"t1": false}))
	on := onSrv.Handler(DefaultV0Sunset)

	offReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)
	onReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/sign-in-policy?tenant_id=t1", nil)

	b.Run("off", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			off.ServeHTTP(rec, offReq.Clone(offReq.Context()))
		}
	})
	b.Run("on", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			on.ServeHTTP(rec, onReq.Clone(onReq.Context()))
		}
	})
}
