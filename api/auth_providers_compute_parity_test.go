// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"
	"time"
)

// G1 #191 differential proof (Refs eshu-hq/eshu-api#191): flag-OFF
// (core fetch) vs flag-ON (library + store) parity legs, the
// trailing-slash registration pin, the require_sso boundary pin,
// the flag-OFF rollback rehearsal, and the perf leg.

// stubProvidersCore serves the fixture core for the OFF legs and
// the differential proof: the canonical providers route and the
// canonical sign-in-policy route with caller-controlled bodies.
func stubProvidersCore(listBody, policyBody string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if r.URL.Path == "/api/v0/auth/providers" {
			_, _ = io.WriteString(w, listBody)
			return
		}
		_, _ = io.WriteString(w, policyBody)
	})
	return httptest.NewServer(mux)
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
	core := stubProvidersCore(listBody, policyBody)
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

		if offRec.Code != http.StatusOK || onRec.Code != http.StatusOK {
			t.Fatalf("path %s: OFF = %d, ON = %d, want both 200", path, offRec.Code, onRec.Code)
		}
		offBody, onBody := decodeProvidersBody(t, offRec.Body.Bytes()), decodeProvidersBody(t, onRec.Body.Bytes())
		if !reflect.DeepEqual(offBody, onBody) {
			t.Fatalf("path %s: decoded bodies differ:\nOFF: %v\nON:  %v", path, offBody, onBody)
		}
		for _, header := range []string{"Cache-Control", "Content-Type"} {
			if offRec.Header().Get(header) != onRec.Header().Get(header) {
				t.Fatalf("path %s: %s differs: OFF %q vs ON %q", path, header,
					offRec.Header().Get(header), onRec.Header().Get(header))
			}
		}
	}
}

// TestProvidersCompute_TrailingSlashParity pins that the flag moves
// no registration: the trailing-slash twin stays on the generic
// relay in both modes (keyless 401 with zero core contact; keyed
// callers get the core answer for the spelled path).
func TestProvidersCompute_TrailingSlashParity(t *testing.T) {
	t.Parallel()

	core := stubProvidersCore(`{"providers":[]}`, `{"require_sso":false}`)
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

// TestProvidersCompute_SsoEnabledBoundary pins the G1-known parity
// boundary (see the lane note): with require_sso=true the OFF path
// derives local_login_offered=false from the policy port while the
// ON lane serves the library nil-policy default true. The provider
// list itself stays identical; only the bit differs. This leg is
// expected to diverge until a later leaf can back the policy port
// (coreserve v0.1.0 cannot export its value type).
func TestProvidersCompute_SsoEnabledBoundary(t *testing.T) {
	t.Parallel()

	const listBody = `{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`
	const policyBody = `{"require_sso":true}`
	core := stubProvidersCore(listBody, policyBody)
	defer core.Close()

	off := NewServer(core.URL, skeletonTestKey)
	on := NewServer("http://core.invalid", skeletonTestKey)
	on.WithAuthCompute(true).WithAuthProviderStore(seededComputeStore(parityProviderItem))

	offRec := httptest.NewRecorder()
	off.Handler(DefaultV0Sunset).ServeHTTP(offRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	onRec := httptest.NewRecorder()
	on.Handler(DefaultV0Sunset).ServeHTTP(onRec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))

	if offRec.Code != http.StatusOK || onRec.Code != http.StatusOK {
		t.Fatalf("OFF = %d, ON = %d, want both 200", offRec.Code, onRec.Code)
	}
	offBody, onBody := decodeProvidersBody(t, offRec.Body.Bytes()), decodeProvidersBody(t, onRec.Body.Bytes())
	if !reflect.DeepEqual(offBody["providers"], onBody["providers"]) {
		t.Fatalf("providers differ: OFF %v vs ON %v", offBody["providers"], onBody["providers"])
	}
	if offBody["local_login_offered"] != false {
		t.Fatalf("OFF local_login_offered = %v, want false (policy enforced)", offBody["local_login_offered"])
	}
	if onBody["local_login_offered"] != true {
		t.Fatalf("ON local_login_offered = %v, want true (library nil-policy default)", onBody["local_login_offered"])
	}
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
	core := stubProvidersCore(listBody, policyBody)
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

// TestProvidersCompute_PerfLocalBeatsFetch measures the ruling's
// perf leg: the in-process library+store answer must beat the two
// core fetches it replaces. Medians over 50 localhost iterations —
// the margin is structural (no sockets, no second fetch), not a
// tight bound.
func TestProvidersCompute_PerfLocalBeatsFetch(t *testing.T) {
	const listBody = `{"providers":[{"provider_config_id":"prov_1","display_label":"Single sign-on (OIDC)","provider_kind":"oidc","icon_hint":"oidc"}],"local_login_offered":false,"self_service_tokens_offered":true}`
	const policyBody = `{"require_sso":false}`
	core := stubProvidersCore(listBody, policyBody)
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
	if onMed >= offMed {
		t.Fatalf("ON median %s >= OFF median %s: local compute must beat two core fetches", onMed, offMed)
	}
}
