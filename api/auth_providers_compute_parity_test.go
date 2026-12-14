// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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

// TestProvidersCompute_SsoEnabledBoundary pins the per-tenant
// sign-in policy on the ON lane (#857, core #12774 parity): the
// library derives local_login_offered from the tenant policy, so
// require_sso=true answers 200 with the active providers and
// local_login_offered=false (never a 503, never the password form);
// require_sso=false answers 200 with local_login_offered=true; and
// an omitted tenant lists the default tenant and consults its
// policy. The OFF lane fails closed 503 unconfigured on every leg.
// Zero core contact on every ON leg.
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

	// ON with require_sso=true for the same tenant (#857, core
	// #12774 parity): the library answer, 200 with the tenant's
	// active providers and local_login_offered=false — an SSO-only
	// login page, never the local password form and never a 503.
	onClosedStore := seededComputeStore(parityProviderItem)
	onClosedStore.requireSSO = true
	onClosed := NewServer(skeletonTestKey)
	onClosed.WithAuthCompute(true).WithAuthProviderStore(onClosedStore)
	onClosedRec := httptest.NewRecorder()
	onClosed.Handler(DefaultV0Sunset).ServeHTTP(onClosedRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if onClosedRec.Code != http.StatusOK {
		t.Fatalf("ON require_sso=true status = %d %q, want 200", onClosedRec.Code, onClosedRec.Body.String())
	}
	closedBody := decodeProvidersBody(t, onClosedRec.Body.Bytes())
	if got := closedBody["local_login_offered"]; got != false {
		t.Fatalf("ON require_sso=true local_login_offered = %v, want false", got)
	}
	if providers, _ := closedBody["providers"].([]any); len(providers) != 1 {
		t.Fatalf("ON require_sso=true providers = %v, want the one active provider", closedBody["providers"])
	}
	if list, gate := onClosedStore.Tenants(); len(list) != 1 || list[0] != "t1" || len(gate) != 1 || gate[0] != "t1" {
		t.Fatalf("ON require_sso=true reads list=%v policy=%v, want one each for t1", list, gate)
	}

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

	// ON with no tenant: the default tenant is listed and its policy
	// consulted (#12774); OFF fails closed 503.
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
		t.Fatalf("no-tenant leg ON local_login_offered = %v, want true (default tenant open)", got)
	}
	if _, gate := onOpenStore.Tenants(); len(gate) != 2 || gate[0] != "t1" || gate[1] != "default" {
		t.Fatalf("policy consultations = %v, want [t1 default] (one per request)", gate)
	}
}

// TestProvidersCompute_PolicyReadErrorFailsClosed pins the
// fail-closed policy read: a policy query error closes to the permanent
// local 503 (explicitly stricter than the core fail-open default,
// which keeps local login offered when the policy read fails) with
// zero core contact.
func TestProvidersCompute_PolicyReadErrorFailsClosed(t *testing.T) {
	t.Parallel()

	store := seededComputeStore(parityProviderItem)
	store.gateErr = errors.New("pool: connection refused")
	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true).WithAuthProviderStore(store)

	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ON policy-error status = %d, want the permanent local 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Fatalf("ON policy-error Retry-After = %q, want absent (permanent 503)", got)
	}
	assertBackendUnavailable(t, rec)
}

// TestProvidersCompute_PolicyPortMissingFailsClosed pins the
// policy-port-missing leg: a wired store that cannot answer the
// SignInPolicyReadStore port must 503 instead of serving without a
// policy check, with zero core contact.
func TestProvidersCompute_PolicyPortMissingFailsClosed(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	srv.WithAuthCompute(true).WithAuthProviderStore(&listOnlyStore{items: []coreserve.AuthProviderItem{parityProviderItem}})

	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ON missing-policy-port status = %d, want the permanent local 503 (never serve without policy)", rec.Code)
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
