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
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// G1 #195 differential proof (Refs eshu-hq/eshu-api#195): flag-OFF
// (core fetch) vs flag-ON (store over the consumer port) parity
// legs, the disclosed divergences, the shared-flag interplay across
// all THREE G1 leaves from one server and one store, the flag-OFF
// rollback rehearsal, and the perf leg.

// stubSetupStateCore serves the fixture core for the OFF legs and
// the differential proof: the canonical setup-state route with a
// caller-controlled body.
func stubSetupStateCore(tb testing.TB, stateBody string) *httptest.Server {
	tb.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, stateBody)
	})
	return newLingerServer(tb, mux)
}

// assertSetupStateCanonicalParity asserts the DifferentialParity
// canonical standard for one OFF/ON recorder pair: 200 on both
// lanes, bodies equal after JSON decoding, and equal Cache-Control
// and Content-Type. Raw-byte equality is not this route's contract:
// both lanes synthesize via writeJSON over the dest-owned
// setupStateBody struct — same field order, same escaping — while
// the decode comparison keeps the contract semantic (decoded keys),
// not byte-for-byte.
func assertSetupStateCanonicalParity(t *testing.T, leg string, offRec, onRec *httptest.ResponseRecorder) {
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

// setupStateOffOn builds the OFF (core fetch) and ON (local store)
// servers over the same seal bit: core answers stateBody for every
// fetch, the store answers needed, and the ON lane echoes mode verbatim.
func setupStateOffOn(tb testing.TB, stateBody string, needed bool, mode string) (off, on *Server, core *httptest.Server) {
	tb.Helper()
	core = stubSetupStateCore(tb, stateBody)
	off = NewServer(core.URL, skeletonTestKey)
	on = NewServer("http://core.invalid", skeletonTestKey)
	on.WithAuthCompute(true).WithAuthProviderStore(seededSetupStateStore(needed)).WithBootstrapMode(mode)
	return off, on, core
}

// TestSetupStateCompute_DifferentialParity proves the flag changes
// nothing observable on the agreed legs: OFF (core fetch) and ON
// (store) answer the same decoded shape with the same
// Cache-Control (absent on both — the seal is never cached) and
// Content-Type for open true/generated, sealed false/generated,
// false/sso-only, false/disabled, both Accepts flat, the v1 alias,
// the slash twin, the /extra subtree, and the ignored ?wizard=1
// query.
func TestSetupStateCompute_DifferentialParity(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		for _, tc := range []struct {
			name string
			body string
			need bool
			mode string
			path string
		}{
			{"open", `{"needs_setup":true,"bootstrap_mode":"generated"}`, true, "generated", "/api/v0/auth/setup-state"},
			{"sealed", `{"needs_setup":false,"bootstrap_mode":"generated"}`, false, "generated", "/api/v0/auth/setup-state"},
			{"sso-only", `{"needs_setup":false,"bootstrap_mode":"sso-only"}`, false, "sso-only", "/api/v0/auth/setup-state"},
			{"disabled", `{"needs_setup":false,"bootstrap_mode":"disabled"}`, false, "disabled", "/api/v0/auth/setup-state"},
			{"v1-alias", `{"needs_setup":false,"bootstrap_mode":"generated"}`, false, "generated", "/api/v1/auth/setup-state"},
			{"slash-twin", `{"needs_setup":true,"bootstrap_mode":"generated"}`, true, "generated", "/api/v0/auth/setup-state/"},
			{"extra-subtree", `{"needs_setup":true,"bootstrap_mode":"generated"}`, true, "generated", "/api/v0/auth/setup-state/extra"},
			{"wizard-query-ignored", `{"needs_setup":true,"bootstrap_mode":"generated"}`, true, "generated", "/api/v0/auth/setup-state?wizard=1"},
		} {
			off, on, core := setupStateOffOn(t, tc.body, tc.need, tc.mode)
			defer core.Close()

			offRec := httptest.NewRecorder()
			offReq := httptest.NewRequest(http.MethodGet, tc.path, nil)
			offReq.Header.Set("Accept", accept)
			off.Handler(DefaultV0Sunset).ServeHTTP(offRec, offReq)

			onRec := httptest.NewRecorder()
			onReq := httptest.NewRequest(http.MethodGet, tc.path, nil)
			onReq.Header.Set("Accept", accept)
			on.Handler(DefaultV0Sunset).ServeHTTP(onRec, onReq)

			assertSetupStateCanonicalParity(t, accept+" "+tc.name, offRec, onRec)
		}
	}
}

// TestSetupStateCompute_TrailingSlashParity pins that the flag
// moves no registration: the trailing-slash twin AND the deeper
// /extra subtree terminate on BOTH lanes (never the standing 401
// other public lanes keep on their twins) — dest matched the route,
// so the core sees the single canonical fetch on the OFF lane and
// nothing at all on the ON lane.
func TestSetupStateCompute_TrailingSlashParity(t *testing.T) {
	t.Parallel()

	core := stubSetupStateCore(t, `{"needs_setup":true,"bootstrap_mode":"generated"}`)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey)
	on := NewServer("http://core.invalid", skeletonTestKey)
	onCounter := InstallCoreCallCounter(on)
	on.WithAuthCompute(true).WithAuthProviderStore(seededSetupStateStore(true)).WithBootstrapMode("generated")

	for _, srv := range []struct {
		name    string
		handler http.Handler
	}{
		{"OFF", off.Handler(DefaultV0Sunset)},
		{"ON", on.Handler(DefaultV0Sunset)},
	} {
		for _, path := range []string{"/api/v0/auth/setup-state/", "/api/v0/auth/setup-state/extra"} {
			rec := httptest.NewRecorder()
			srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s = %d, want the terminated 200 (twin and subtree terminate, never 401)", srv.name, path, rec.Code)
			}
			if got, _ := decodeSetupStateBody(t, rec.Body.Bytes()); !got {
				t.Errorf("%s %s body = %q, want the open seal bit", srv.name, path, rec.Body.String())
			}
		}
	}
	onCounter.AssertZero(t, "ON twin and subtree")
}

// TestSetupStateCompute_FlagOffRollback rehearses the rollback: with
// the flag explicitly OFF and a store wired, the route still
// core-fetches — exactly 1 outbound call per spelling (exact,
// twin, v1) of the canonical core path — and answers the legacy
// bytes. The flag is the only switch; unsetting it restores the
// pre-leaf behavior bit for bit.
func TestSetupStateCompute_FlagOffRollback(t *testing.T) {
	t.Parallel()

	core := stubSetupStateCore(t, `{"needs_setup":true,"bootstrap_mode":"generated"}`)
	defer core.Close()

	srv := NewServer(core.URL, skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(false).WithAuthProviderStore(seededSetupStateStore(false)).WithBootstrapMode("disabled")

	for _, path := range []string{"/api/v0/auth/setup-state", "/api/v0/auth/setup-state/", "/api/v1/auth/setup-state"} {
		before := counter.Calls()
		recorder := httptest.NewRecorder()
		srv.Handler(DefaultV0Sunset).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))

		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: flag-OFF status = %d, want the legacy 200", path, recorder.Code)
		}
		if delta := counter.Calls() - before; delta != 1 {
			t.Fatalf("%s: flag-OFF core calls = %d, want exactly 1 (the legacy single fetch)", path, delta)
		}
		if got, mode := decodeSetupStateBody(t, recorder.Body.Bytes()); !got || mode != "generated" {
			t.Fatalf("%s: flag-OFF state = (%v, %q), want the fetched (true, generated)", path, got, mode)
		}
	}
}

// interplaySetupStore is the three-lane fake behind the shared-flag
// interplay proof: the provider listing, both require_sso readers
// (gate and public port), and the seal read over one flag pair, so
// ALL THREE G1 leaves run from the same server and the same store.
type interplaySetupStore struct {
	requireSSO bool
	needed     bool
	mode       string
}

func (s *interplaySetupStore) ListLoginProviders(_ context.Context, tenantID string) ([]coreserve.AuthProviderItem, error) {
	if tenantID == "" {
		return nil, nil
	}
	return []coreserve.AuthProviderItem{parityProviderItem}, nil
}

func (s *interplaySetupStore) GetRequireSSO(_ context.Context, _ string) (bool, error) {
	return s.requireSSO, nil
}

func (s *interplaySetupStore) GetPublicRequireSSO(ctx context.Context, _ string) (bool, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "auth sign-in policy read"})
	return s.requireSSO, nil
}

func (s *interplaySetupStore) SetupNeeded(ctx context.Context) (bool, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "auth setup state read"})
	return s.needed, nil
}

// TestSetupStateCompute_SharedFlagInterplay pins ALL THREE leaves
// from the same server and the same store: on a gated
// (require_sso=true) tenant the providers lane answers the local
// 503 while the sign-in-policy lane answers 200-true (true is data,
// never denial) and the setup-state lane answers its own 200 seal
// bit; on an open tenant all three answer 200. Zero core contact
// on every ON leg.
func TestSetupStateCompute_SharedFlagInterplay(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		requireSSO    bool
		wantProviders int
		wantSignIn    bool
		wantNeeded    bool
	}{
		{"gated", true, http.StatusServiceUnavailable, true, true},
		{"open", false, http.StatusOK, false, false},
	} {
		store := &interplaySetupStore{requireSSO: tc.requireSSO, needed: tc.wantNeeded, mode: "generated"}
		srv := NewServer("http://core.invalid", skeletonTestKey)
		counter := InstallCoreCallCounter(srv)
		srv.WithAuthCompute(true).WithAuthProviderStore(store).WithBootstrapMode(store.mode)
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
		if got := decodeSignInPolicyBody(t, signInRec.Body.Bytes()); got != tc.wantSignIn {
			t.Fatalf("%s: sign-in-policy require_sso = %v, want %v", tc.name, got, tc.wantSignIn)
		}

		setupRec := httptest.NewRecorder()
		handler.ServeHTTP(setupRec,
			httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil))
		if setupRec.Code != http.StatusOK {
			t.Fatalf("%s: setup-state status = %d, want the 200 seal bit", tc.name, setupRec.Code)
		}
		if got, mode := decodeSetupStateBody(t, setupRec.Body.Bytes()); got != tc.wantNeeded || mode != "generated" {
			t.Fatalf("%s: setup-state = (%v, %q), want (%v, %q)", tc.name, got, mode, tc.wantNeeded, "generated")
		}
		counter.AssertZero(t, tc.name+" interplay")
	}
}

// TestSetupStateCompute_LocalVsFetchEvidence records the ruling's
// perf leg as evidence only (NON-GATE): the in-process store answer
// versus the single core fetch it replaces. Medians over 50
// localhost iterations ride t.Logf for the record; the comparison
// never fails the suite — shared-host timing is not a correctness
// signal, and the structural margin (no socket) is proven by
// construction, not by a bound. The per-iteration 200 assertions
// stay: every measured sample must be a successful answer on both
// legs.
func TestSetupStateCompute_LocalVsFetchEvidence(t *testing.T) {
	core := stubSetupStateCore(t, `{"needs_setup":true,"bootstrap_mode":"generated"}`)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := NewServer("http://core.invalid", skeletonTestKey)
	onSrv.WithAuthCompute(true).WithAuthProviderStore(seededSetupStateStore(true)).WithBootstrapMode("generated")
	on := onSrv.Handler(DefaultV0Sunset)

	const iters = 50
	offTimes, onTimes := make([]time.Duration, 0, iters), make([]time.Duration, 0, iters)
	for i := 0; i < iters; i++ {
		start := time.Now()
		rec := httptest.NewRecorder()
		off.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("OFF iter %d status = %d, want 200", i, rec.Code)
		}
		offTimes = append(offTimes, time.Since(start))

		start = time.Now()
		rec = httptest.NewRecorder()
		on.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil))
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
	t.Logf("setup-state perf: OFF (core fetch) median %s vs ON (local compute) median %s over %d iters", offMed, onMed, iters)
}

// BenchmarkSetupStateCompute measures the setup-state ON/OFF legs
// per the OIDC-pair termination latency shape
// (api/oidc_latency_test.go): the same stub core the differential
// proof drives, the full production chain on both legs, bare
// per-iteration clones. Evidence only — the comparison never gates.
func BenchmarkSetupStateCompute(b *testing.B) {
	core := stubSetupStateCore(b, `{"needs_setup":true,"bootstrap_mode":"generated"}`)
	b.Cleanup(core.Close)

	off := NewServer(core.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := NewServer("http://core.invalid", skeletonTestKey)
	onSrv.WithAuthCompute(true).WithAuthProviderStore(seededSetupStateStore(true)).WithBootstrapMode("generated")
	on := onSrv.Handler(DefaultV0Sunset)

	offReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
	onReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)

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
