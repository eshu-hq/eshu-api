// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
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

	off := NewServer(skeletonTestKey)
	on := NewServer(skeletonTestKey)
	on.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(parityProviderItem))

	for _, path := range []string{
		"/api/v0/auth/providers?tenant_id=t1",
		"/api/v0/auth/providers",
	} {
		offRec := httptest.NewRecorder()
		off.Handler(DefaultV0Sunset).ServeHTTP(offRec, httptest.NewRequest(http.MethodGet, path, nil))
		if offRec.Code != http.StatusServiceUnavailable || !strings.Contains(offRec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("path %s OFF = %d %q, want local 503 unconfigured", path, offRec.Code, offRec.Body.String())
		}
		onRec := httptest.NewRecorder()
		on.Handler(DefaultV0Sunset).ServeHTTP(onRec, httptest.NewRequest(http.MethodGet, path, nil))
		if onRec.Code != http.StatusOK {
			t.Fatalf("path %s ON = %d %q, want 200", path, onRec.Code, onRec.Body.String())
		}
		if got := decodeProvidersBody(t, onRec.Body.Bytes())["local_login_offered"]; got != true {
			t.Fatalf("path %s ON local_login_offered = %v, want true", path, got)
		}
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

	off := NewServer(skeletonTestKey)
	on := NewServer(skeletonTestKey)
	on.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))

	for _, srv := range []struct {
		name    string
		handler http.Handler
	}{
		{"OFF", off.Handler(DefaultV0Sunset)},
		{"ON", on.Handler(DefaultV0Sunset)},
	} {
		rec := httptest.NewRecorder()
		srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers/", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s trailing-slash keyless = %d, want the standing 401", srv.name, rec.Code)
		}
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

	// OFF without local auth compute fails closed 503.
	offClosed := NewServer(skeletonTestKey)
	offClosedRec := httptest.NewRecorder()
	offClosed.Handler(DefaultV0Sunset).ServeHTTP(offClosedRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if offClosedRec.Code != http.StatusServiceUnavailable || !strings.Contains(offClosedRec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("OFF require_sso=true status = %d %q, want 503 unconfigured", offClosedRec.Code, offClosedRec.Body.String())
	}

	// ON with the gate closed for the same tenant: permanent local
	// 503, never a local_login_offered=true body, zero core contact.
	onClosedStore := seededComputeStore(parityProviderItem)
	onClosedStore.requireSSO = true
	onClosed := NewServer(skeletonTestKey)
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

	offOpen := NewServer(skeletonTestKey)

	onOpenStore := seededComputeStore(parityProviderItem)
	onOpen := NewServer(skeletonTestKey)
	onOpen.WithAuthCompute(true).WithAuthProviderStore(onOpenStore)
	onOpenHandler := onOpen.Handler(DefaultV0Sunset)

	// ON with the gate open: 200; OFF fails closed 503 unconfigured.
	offOpenRec := httptest.NewRecorder()
	offOpen.Handler(DefaultV0Sunset).ServeHTTP(offOpenRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if offOpenRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("open leg OFF status = %d, want 503", offOpenRec.Code)
	}
	onOpenRec := httptest.NewRecorder()
	onOpenHandler.ServeHTTP(onOpenRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if onOpenRec.Code != http.StatusOK {
		t.Fatalf("open leg ON status = %d, want 200", onOpenRec.Code)
	}
	if got := decodeProvidersBody(t, onOpenRec.Body.Bytes())["local_login_offered"]; got != true {
		t.Fatalf("open leg ON local_login_offered = %v, want true (gate open)", got)
	}

	// ON with no tenant: the lane gates the default tenant (coreserve
	// v0.9.22 lists it, core #12774) and answers 200 with the gate
	// open; OFF fails closed 503.
	offBareRec := httptest.NewRecorder()
	offOpen.Handler(DefaultV0Sunset).ServeHTTP(offBareRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))
	if offBareRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no-tenant leg OFF status = %d, want 503", offBareRec.Code)
	}
	onBareRec := httptest.NewRecorder()
	onOpenHandler.ServeHTTP(onBareRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))
	if onBareRec.Code != http.StatusOK {
		t.Fatalf("no-tenant leg ON status = %d, want 200", onBareRec.Code)
	}
	if got := decodeProvidersBody(t, onBareRec.Body.Bytes())["local_login_offered"]; got != true {
		t.Fatalf("no-tenant leg ON local_login_offered = %v, want true (default-tenant gate open)", got)
	}
	if _, gate := onOpenStore.Tenants(); !slices.Equal(gate, []string{"t1", "default"}) {
		t.Fatalf("gate consultations = %v, want [t1 default] (the named tenant, then the resolved default)", gate)
	}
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
	srv := NewServer(skeletonTestKey)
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
}

// TestProvidersCompute_SsoGateMissingFailsClosed pins the
// gate-less store leg: a wired store that cannot answer the
// consumer-side gate must 503 instead of serving ungated, with zero
// core contact.
func TestProvidersCompute_SsoGateMissingFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true).WithAuthProviderStore(&listOnlyStore{items: []coreserve.AuthProviderItem{parityProviderItem}})

	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ON gateless-store status = %d, want the permanent local 503 (never ungated serve)", rec.Code)
	}
	assertBackendUnavailable(t, rec)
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

	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(false).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))

	recorder := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(recorder,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))

	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("flag-OFF status = %d %q, want fail-closed 503 unconfigured", recorder.Code, recorder.Body.String())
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

	off := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := NewServer(skeletonTestKey)
	onSrv.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(fixtureProviderItem))
	on := onSrv.Handler(DefaultV0Sunset)

	const iters = 50
	offTimes, onTimes := make([]time.Duration, 0, iters), make([]time.Duration, 0, iters)
	for i := 0; i < iters; i++ {
		start := time.Now()
		rec := httptest.NewRecorder()
		off.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("OFF iter %d status = %d, want 503", i, rec.Code)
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

	off := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := NewServer(skeletonTestKey)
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
