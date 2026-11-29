// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"errors"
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

// G1 #191 differential proof (Refs eshu-hq/eshu-api#191): flag-OFF
// (core fetch) vs flag-ON (library + store) parity legs, the
// trailing-slash registration pin, the require_sso boundary pin,
// the flag-OFF rollback rehearsal, and the perf leg.

// stubProvidersCore serves the fixture core for the OFF legs and
// the differential proof: the canonical providers route and the
// canonical sign-in-policy route with caller-controlled bodies.
func stubProvidersCore(tb testing.TB, listBody, policyBody string) *httptest.Server {
	tb.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if r.URL.Path == "/api/v0/auth/providers" {
			_, _ = io.WriteString(w, listBody)
			return
		}
		_, _ = io.WriteString(w, policyBody)
	})
	return newLingerServer(tb, mux)
}

func decodeProvidersBody(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode providers body %q: %v", raw, err)
	}
	return decoded
}

// assertProvidersCanonicalParity asserts the DifferentialParity
// canonical standard for one OFF/ON recorder pair: 200 on both
// lanes, bodies equal after JSON decoding (key order, escaping,
// and trailing whitespace are unobservable in JSON), and equal
// Cache-Control and Content-Type. Raw-byte equality is not this
// route's contract: ON relays the pinned library rendering
// verbatim (sorted map keys, HTML-unescaped, trailing newline)
// while OFF synthesizes via json.Marshal over the legacy struct
// (field order, HTML-escaped, no newline), and neither lane emits
// a byte-derived validator — do not post-process library bytes to
// force it (N1).
func assertProvidersCanonicalParity(t *testing.T, leg string, offRec, onRec *httptest.ResponseRecorder) {
	t.Helper()
	if offRec.Code != http.StatusOK || onRec.Code != http.StatusOK {
		t.Fatalf("%s: OFF = %d, ON = %d, want both 200", leg, offRec.Code, onRec.Code)
	}
	offBody, onBody := decodeProvidersBody(t, offRec.Body.Bytes()), decodeProvidersBody(t, onRec.Body.Bytes())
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

// TestProvidersCompute_DifferentialParity proves the flag changes
// nothing observable on the agreed legs: OFF (core fetch) and ON
// (library + store) answer the same decoded shape with the same
// Cache-Control and Content-Type for an sso-disabled tenant, for
// the empty tenant, and for the trailing-slash twin.
func TestProvidersCompute_DifferentialParity(t *testing.T) {
	t.Parallel()

	const listBody = `{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`
	const policyBody = `{"require_sso":false}`
	core := stubProvidersCore(t, listBody, policyBody)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey)
	on := NewServer("http://core.invalid", skeletonTestKey)
	on.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(parityProviderItem))

	for _, path := range []string{
		"/api/v0/auth/providers?tenant_id=t1",
		"/api/v0/auth/providers",
	} {
		offRec := httptest.NewRecorder()
		off.Handler(DefaultV0Sunset).ServeHTTP(offRec, httptest.NewRequest(http.MethodGet, path, nil))
		onRec := httptest.NewRecorder()
		on.Handler(DefaultV0Sunset).ServeHTTP(onRec, httptest.NewRequest(http.MethodGet, path, nil))

		assertProvidersCanonicalParity(t, "path "+path, offRec, onRec)
	}
}

// TestProvidersCompute_TrailingSlashParity pins that the flag moves
// no registration: the trailing-slash twin stays on the generic
// relay in both modes (keyless 401 with zero core contact; keyed
// callers get the core answer for the spelled path).
func TestProvidersCompute_TrailingSlashParity(t *testing.T) {
	t.Parallel()

	core := stubProvidersCore(t, `{"providers":[]}`, `{"require_sso":false}`)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey)
	offCounter := InstallCoreCallCounter(off)
	on := NewServer(core.URL, skeletonTestKey)
	onCounter := InstallCoreCallCounter(on)
	on.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))

	for _, srv := range []struct {
		name    string
		handler http.Handler
		counter *CoreCallCounter
	}{
		{"OFF", off.Handler(DefaultV0Sunset), offCounter},
		{"ON", on.Handler(DefaultV0Sunset), onCounter},
	} {
		rec := httptest.NewRecorder()
		srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers/", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s trailing-slash keyless = %d, want the standing 401", srv.name, rec.Code)
		}
		srv.counter.AssertZero(t, srv.name+" trailing-slash keyless")
	}
}

// TestProvidersCompute_SsoEnabledBoundary pins the per-tenant SSO
// gate: the ON lane consults require_sso before serving. With
// require_sso=true the OFF path derives local_login_offered=false
// from the policy port while the ON lane for the same tenant
// answers the permanent local 503 with never a
// local_login_offered=true body; with require_sso=false and with no
// tenant the ON lane answers 200 matching OFF. The provider list
// itself stays identical; only the gate differs. Zero core contact
// on every ON leg.
//
// Equality note: the open/no-tenant legs assert canonical parity
// — 200 both lanes, equal Cache-Control and Content-Type, bodies
// equal after JSON decoding (the DifferentialParity standard) —
// not raw bytes; ON relays the pinned library rendering verbatim
// (sorted map keys, HTML-unescaped, trailing newline); OFF
// synthesizes via json.Marshal over the legacy struct (field order,
// HTML-escaped, no newline); key order, escaping, trailing
// whitespace are unobservable in JSON and neither lane emits a
// byte-derived validator, so raw-byte equality is not this route's
// contract; do not post-process library bytes to force it (N1).
func TestProvidersCompute_SsoEnabledBoundary(t *testing.T) {
	t.Parallel()

	const listBody = `{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`

	// OFF with require_sso=true: 200 with local_login_offered=false.
	policyClosed := stubProvidersCore(t, listBody, `{"require_sso":true}`)
	defer policyClosed.Close()
	offClosed := NewServer(policyClosed.URL, skeletonTestKey)
	offClosedRec := httptest.NewRecorder()
	offClosed.Handler(DefaultV0Sunset).ServeHTTP(offClosedRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if offClosedRec.Code != http.StatusOK {
		t.Fatalf("OFF require_sso=true status = %d, want 200", offClosedRec.Code)
	}
	if got := decodeProvidersBody(t, offClosedRec.Body.Bytes())["local_login_offered"]; got != false {
		t.Fatalf("OFF require_sso=true local_login_offered = %v, want false (policy enforced)", got)
	}

	// ON with the gate closed for the same tenant: permanent local
	// 503, never a local_login_offered=true body, zero core contact.
	onClosedStore := seededComputeStore(parityProviderItem)
	onClosedStore.requireSSO = true
	onClosed := NewServer("http://core.invalid", skeletonTestKey)
	onClosedCounter := InstallCoreCallCounter(onClosed)
	onClosed.WithAuthCompute(true).WithAuthProviderStore(onClosedStore)
	onClosedRec := httptest.NewRecorder()
	onClosed.Handler(DefaultV0Sunset).ServeHTTP(onClosedRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if onClosedRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ON require_sso=true status = %d, want the permanent local 503", onClosedRec.Code)
	}
	if got := onClosedRec.Header().Get("Retry-After"); got != "" {
		t.Fatalf("ON require_sso=true Retry-After = %q, want absent (permanent 503)", got)
	}
	if strings.Contains(onClosedRec.Body.String(), `"local_login_offered":true`) {
		t.Fatalf("ON require_sso=true body offers local login: %q", onClosedRec.Body.String())
	}
	assertBackendUnavailable(t, onClosedRec)
	onClosedCounter.AssertZero(t, "ON require_sso=true")

	// OFF with require_sso=false: the 200 baseline the open ON legs
	// must match.
	policyOpen := stubProvidersCore(t, listBody, `{"require_sso":false}`)
	defer policyOpen.Close()
	offOpen := NewServer(policyOpen.URL, skeletonTestKey)

	onOpenStore := seededComputeStore(parityProviderItem)
	onOpen := NewServer("http://core.invalid", skeletonTestKey)
	onOpenCounter := InstallCoreCallCounter(onOpen)
	onOpen.WithAuthCompute(true).WithAuthProviderStore(onOpenStore)
	onOpenHandler := onOpen.Handler(DefaultV0Sunset)

	// ON with the gate open: 200 matching OFF.
	offOpenRec := httptest.NewRecorder()
	offOpen.Handler(DefaultV0Sunset).ServeHTTP(offOpenRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	onOpenRec := httptest.NewRecorder()
	onOpenHandler.ServeHTTP(onOpenRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	assertProvidersCanonicalParity(t, "open leg", offOpenRec, onOpenRec)
	if got := decodeProvidersBody(t, onOpenRec.Body.Bytes())["local_login_offered"]; got != true {
		t.Fatalf("open leg ON local_login_offered = %v, want true (gate open)", got)
	}

	// ON with no tenant: the gate is skipped (core parity) and the
	// lane answers the 200 zero default matching OFF.
	offBareRec := httptest.NewRecorder()
	offOpen.Handler(DefaultV0Sunset).ServeHTTP(offBareRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))
	onBareRec := httptest.NewRecorder()
	onOpenHandler.ServeHTTP(onBareRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))
	assertProvidersCanonicalParity(t, "no-tenant leg", offBareRec, onBareRec)
	if got := decodeProvidersBody(t, onBareRec.Body.Bytes())["local_login_offered"]; got != true {
		t.Fatalf("no-tenant leg ON local_login_offered = %v, want true (gate skipped)", got)
	}
	if got := onOpenStore.GateCalls(); got != 1 {
		t.Fatalf("gate consultations = %d, want exactly 1 (tenant leg only; the no-tenant default skips the gate)", got)
	}
	onOpenCounter.AssertZero(t, "ON open legs")
}

// TestProvidersCompute_SsoGateQueryErrorFailsClosed pins the
// fail-closed gate read: a gate query error closes to the permanent
// local 503 (explicitly stricter than the core fail-open default,
// which keeps local login offered when the policy read fails) with
// zero core contact.
func TestProvidersCompute_SsoGateQueryErrorFailsClosed(t *testing.T) {
	t.Parallel()

	store := seededComputeStore(parityProviderItem)
	store.gateErr = errors.New("pool: connection refused")
	srv := NewServer("http://core.invalid", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(true).WithAuthProviderStore(store)

	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ON gate-error status = %d, want the permanent local 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Fatalf("ON gate-error Retry-After = %q, want absent (permanent 503)", got)
	}
	assertBackendUnavailable(t, rec)
	counter.AssertZero(t, "ON gate-error")
}

// TestProvidersCompute_SsoGateMissingFailsClosed pins the
// gate-less store leg: a wired store that cannot answer the
// consumer-side gate must 503 instead of serving ungated, with zero
// core contact.
func TestProvidersCompute_SsoGateMissingFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(true).WithAuthProviderStore(&listOnlyStore{items: []coreserve.AuthProviderItem{parityProviderItem}})

	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ON gateless-store status = %d, want the permanent local 503 (never ungated serve)", rec.Code)
	}
	assertBackendUnavailable(t, rec)
	counter.AssertZero(t, "ON gateless-store")
}

// TestProvidersCompute_FlagOffRollback rehearses the rollback: with
// the flag explicitly OFF and a store wired, the route still
// core-fetches (exactly 2 outbound calls, list plus port, the legacy
// shape) and answers the legacy bytes. The flag is the only switch;
// unsetting it restores the pre-leaf behavior bit for bit.
func TestProvidersCompute_FlagOffRollback(t *testing.T) {
	t.Parallel()

	const listBody = `{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`
	const policyBody = `{"require_sso":false}`
	core := stubProvidersCore(t, listBody, policyBody)
	defer core.Close()

	srv := NewServer(core.URL, skeletonTestKey)
	counter := InstallCoreCallCounter(srv)
	srv.WithAuthCompute(false).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))

	recorder := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(recorder,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("flag-OFF status = %d, want the legacy 200", recorder.Code)
	}
	if got := counter.Calls(); got != 2 {
		t.Fatalf("flag-OFF core calls = %d, want exactly 2 (list plus port, the legacy shape)", got)
	}
	body := decodeProvidersBody(t, recorder.Body.Bytes())
	if body["local_login_offered"] != true {
		t.Fatalf("flag-OFF local_login_offered = %v, want true (policy disabled)", body["local_login_offered"])
	}
}

// TestProvidersCompute_LocalVsFetchEvidence records the ruling's
// perf leg as evidence only (NON-GATE): the in-process
// library+store answer versus the two core fetches it replaces.
// Medians over 50 localhost iterations ride t.Logf for the record;
// the comparison never fails the suite — shared-host timing is not
// a correctness signal, and the structural margin (no sockets, no
// second fetch) is proven by construction, not by a bound. The
// per-iteration 200 assertions stay: every measured sample must be
// a successful answer on both legs.
func TestProvidersCompute_LocalVsFetchEvidence(t *testing.T) {
	const listBody = `{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`
	const policyBody = `{"require_sso":false}`
	core := stubProvidersCore(t, listBody, policyBody)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := NewServer("http://core.invalid", skeletonTestKey)
	onSrv.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))
	on := onSrv.Handler(DefaultV0Sunset)

	const iters = 50
	offTimes, onTimes := make([]time.Duration, 0, iters), make([]time.Duration, 0, iters)
	for i := 0; i < iters; i++ {
		start := time.Now()
		rec := httptest.NewRecorder()
		off.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("OFF iter %d status = %d, want 200", i, rec.Code)
		}
		offTimes = append(offTimes, time.Since(start))

		start = time.Now()
		rec = httptest.NewRecorder()
		on.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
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
	t.Logf("providers perf: OFF (core fetch) median %s vs ON (local compute) median %s over %d iters", offMed, onMed, iters)
}

// BenchmarkProvidersCompute measures the providers ON/OFF legs per
// the OIDC-pair termination latency shape
// (api/oidc_latency_test.go): the same stub core the differential
// proof drives, the full production chain on both legs, bare
// per-iteration clones. Evidence only — the comparison never gates.
func BenchmarkProvidersCompute(b *testing.B) {
	const listBody = `{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`
	const policyBody = `{"require_sso":false}`
	core := stubProvidersCore(b, listBody, policyBody)
	b.Cleanup(core.Close)

	off := NewServer(core.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := NewServer("http://core.invalid", skeletonTestKey)
	onSrv.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))
	on := onSrv.Handler(DefaultV0Sunset)

	offReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)
	onReq := httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil)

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
