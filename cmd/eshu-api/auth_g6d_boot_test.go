// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Auth-G6d L1 boot (eshu-hq/eshu-api#603): with the compute flag on, the
// G2 chain built, and the provider_probe pool configured, the boot builds
// a coreserve NewCoreServeMux whose handlers read and flip the
// provider_probe pool and hands it to the G6 seam. Any other state mounts
// nothing, so the two G6d routes answer their legacy lane (flag off) or the G1 local 503 (flag
// on).

// g6dProviderProbeTestDSN is a dead-port DSN on its own login: the pool
// opens lazily, so the boot never dials it.
const g6dProviderProbeTestDSN = "postgres://g6dpp7k:g6dpppw7k@127.0.0.1:1/g2db?sslmode=disable"

// g6dSecretFragments must never appear in a log line or boot error.
var g6dSecretFragments = []string{"g6dpppw7k", "g6dpp7k"}

// g6dTestPools opens lazy pools for the selected entries.
func g6dTestPools(t *testing.T, session, audit, providerProbe bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if providerProbe {
		vars[authwrite.ProviderProbeDSNEnv] = g6dProviderProbeTestDSN
	}
	cfg, err := authwrite.LoadConfig(bootEnv(vars))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	return pools
}

// g6dWarnLines returns the auth-G6d unmounted WARN lines of a JSON log.
func g6dWarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG6dUnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

// g6dRequest serves one G6d route (wildcards filled) with an empty JSON
// body through the full chain.
func g6dRequest(h http.Handler, route string, cred func(*http.Request)) *httptest.ResponseRecorder {
	method, path, _ := strings.Cut(route, " ")
	path = strings.ReplaceAll(path, "{provider_config_id}", "pc-boot")
	req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", "corr-boot")
	cred(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertNoG6dSecrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoSecrets(t, what, text)
	for _, frag := range g6dSecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG6dBootMountsTheLibrary pins the mount: with the G2 pools and the
// provider_probe pool set, every G6d route answers a credential-less call
// with the library's own 401 (the screaming core would fail the test), the
// boot logs no G6d WARN and auth_g6d_mounted=true, the wiring line names
// auth-G6d, and no other G6 class mux is built.
func TestAuthG6dBootMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g6dTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil || lib.g6d == nil {
		t.Fatal("boot did not mount both the G2 and the G6d library")
	}
	if lib.g6a != nil || lib.g6b != nil || lib.g6c != nil {
		t.Fatal("the G6d boot built another G6 class mux")
	}
	if !strings.Contains(logs, `"auth_g6d_mounted":true`) || !strings.Contains(logs, "auth-G6d routes are mounted") {
		t.Errorf("boot log %q lacks auth_g6d_mounted=true and the mounted wave", logs)
	}
	if !strings.Contains(logs, `"auth_g6d_egress_guard":"strict"`) {
		t.Errorf("boot log %q lacks auth_g6d_egress_guard=strict", logs)
	}
	if warns := g6dWarnLines(logs); len(warns) != 0 {
		t.Errorf("auth-G6d WARN lines with the provider_probe pool set: %v", warns)
	}
	for _, route := range api.AuthG6dRoutes() {
		rec := g6dRequest(srv.Handler(""), route, func(*http.Request) {})
		if !libraryAnswered(rec) {
			t.Errorf("%s [no credential] = %d %q, want the library 401", route, rec.Code, rec.Body.String())
		}
	}
	assertNoG6dSecrets(t, "log", logs)
}

// TestAuthG6dBootWithoutPoolMountsNothing pins the fail-closed states: no
// G6d mux, the G1 local 503 on every G6d route, never the relay, and
// exactly one auth-G6d WARN at boot (none per request) naming every absent
// variable, never a value. The G2 lane is unaffected.
func TestAuthG6dBootWithoutPoolMountsNothing(t *testing.T) {
	cases := []struct {
		name                          string
		key                           string
		session, audit, providerProbe bool
		wantG2                        bool
		absent, present               []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.ProviderProbeDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.ProviderProbeDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "provider_probe only", key: "key", providerProbe: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.ProviderProbeDSNEnv, apiKeyEnvVar},
		},
		{
			name: "provider_probe and session", key: "key", session: true, providerProbe: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.ProviderProbeDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, providerProbe: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.ProviderProbeDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.providerProbe {
				pools = g6dTestPools(t, tc.session, tc.audit, tc.providerProbe)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g6d != nil {
				t.Fatal("G6d mux built without its preconditions")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g6d_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g6d_mounted=false", logs.String())
			}
			cookie := func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g6d-boot-cookie"})
			}
			for _, route := range api.AuthG6dRoutes() {
				for i, cred := range []func(*http.Request){bearer("key"), cookie, func(*http.Request) {}} {
					rec := g6dRequest(srv.Handler(""), route, cred)
					if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
						t.Errorf("%s [credential %d] = %d %q, want the G1 local 503", route, i, rec.Code, rec.Body.String())
					}
				}
			}
			warns := g6dWarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G6d WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, api.AuthG6dRoutes()...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG6dSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG6dBootRegistersPoolStats pins the provider_probe pool gauges and
// its connect-failure rows on GET /metrics beside the G2 pools (three pools
// x nine reasons, all zero), and that the G6d wiring audit decorator
// shares the one audit counter (two rows, not four).
func TestAuthG6dBootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g6dTestPools(t, true, true, true))
	if err != nil || lib.g6d == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G6d mounted %v)", err, lib != nil && lib.g6d != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	if !strings.Contains(body, `pool="`+authG6dProviderProbePoolLabel+`"`) {
		t.Errorf("GET /metrics lacks the %s pool", authG6dProviderProbePoolLabel)
	}
	reasons := authwrite.ConnectReasons()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), 3*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d", otelsdk.ConnectFailuresMetric, got, want)
	}
	for _, r := range reasons {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG6dProviderProbePoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("provider_probe %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G6d audit decorator shares the G2 counter", authAuditEventsMetric, n)
	}
	assertNoG6dSecrets(t, "metrics", body)
}

// TestAuthG6dAuditAppendSurvivesExpiredRequest pins the G6d wiring's
// GovernanceAudit (G6/G7 ruling section 7): it is the G4 decorator over
// the AUDIT pool (never the provider_probe pool), sharing the chain's
// counter, and an append handed an already expired request context still
// runs on a live context bounded by core's 500ms and is counted.
func TestAuthG6dAuditAppendSurvivesExpiredRequest(t *testing.T) {
	_, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g6dTestPools(t, true, true, true))
	if err != nil || lib.chain == nil {
		t.Fatalf("applyAuthComputeWith() = %v (chain %v)", err, lib != nil && lib.chain != nil)
	}
	pools := g6dTestPools(t, true, true, true)
	store, err := authG6dAuditStore(lib, authLibraryInputs{pools: pools, log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("authG6dAuditStore: %v", err)
	}
	shared := lib.chain.audit.(*countingAuditAppender)
	if store.counted.counter != shared.counter {
		t.Fatal("the G6d audit decorator does not share the chain's audit counter")
	}
	inner := &ctxStore{}
	store.store, store.counted.next = inner, inner
	expired, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-expired.Done()
	if err := store.Append(expired, make([]coreserve.GovernanceAuditEvent, 1)); err != nil {
		t.Fatalf("Append on an expired request = %v", err)
	}
	if inner.appends != 1 || inner.ctxErr != nil || !inner.hadCancel || inner.deadline <= 0 || inner.deadline > authG4AuditAppendTimeout {
		t.Fatalf("append ran %d times, ctx err %v, deadline %s, want one append on a live context within %s",
			inner.appends, inner.ctxErr, inner.deadline, authG4AuditAppendTimeout)
	}
	if _, err := authG6dAuditStore(lib, authLibraryInputs{pools: g6dTestPools(t, true, false, true), log: slog.New(slog.DiscardHandler)}); err == nil {
		t.Fatal("authG6dAuditStore without the audit pool = nil error, want a refusal")
	}
}

// TestAuthG6dUnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to
// the seam's own route list (api.AuthG6dRoutes): every route appears once,
// and the WARN names no other /api/ route (not create, update, revert or
// disable).
func TestAuthG6dUnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	warnAuthG6dUnmounted(slog.New(slog.NewTextHandler(&buf, nil)), []string{authwrite.ProviderProbeDSNEnv})
	text := buf.String()
	routes := api.AuthG6dRoutes()
	if len(routes) != 2 {
		t.Fatalf("seam routes = %d, want the two G6d routes", len(routes))
	}
	for _, route := range routes {
		if got := strings.Count(text, route+","); got+strings.Count(text, route+" answer") != 1 {
			t.Errorf("WARN names %q %d times, want once", route, got)
		}
	}
	if listed := strings.Count(text, " /api/"); listed != len(routes) {
		t.Errorf("WARN lists %d /api/ entries, want %d", listed, len(routes))
	}
	for _, other := range []string{"/revert", "/disable", "provider-configs,", "provider_config_id},"} {
		if strings.Contains(text, other) {
			t.Errorf("WARN names %s, a G6b route", other)
		}
	}
}

// TestAuthG6dBootRefusesWithoutGuard pins the fail-closed guard mount:
// when the probe client constructor returns nil or fails, the G6d mux is
// not built, both routes answer the G1 local 503, and the boot logs
// exactly one WARN naming the guard — with auth_g6d_mounted=false and the
// egress guard unmounted for that reason.
func TestAuthG6dBootRefusesWithoutGuard(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client *http.Client
		err    error
	}{
		{name: "nil", client: nil, err: nil},
		{name: "failed", client: nil, err: errors.New("guard build refused")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := authG6dNewProbeClient
			authG6dNewProbeClient = func() (*http.Client, error) { return tc.client, tc.err }
			t.Cleanup(func() { authG6dNewProbeClient = prev })
			core := screamingCore(t)
			defer core.Close()
			srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g6dTestPools(t, true, true, true))
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g6d != nil {
				t.Fatal("G6d mux built without a probe client")
			}
			if lib.g2 == nil {
				t.Fatal("the G2 lane did not mount beside the refused G6d")
			}
			if !strings.Contains(logs, `"auth_g6d_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g6d_mounted=false", logs)
			}
			if !strings.Contains(logs, `"auth_g6d_egress_guard":"unmounted:`+authG6dGuardAbsent+`"`) {
				t.Errorf("boot log %q lacks the unmounted guard reason", logs)
			}
			cookie := func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g6d-boot-cookie"})
			}
			for _, route := range api.AuthG6dRoutes() {
				for i, cred := range []func(*http.Request){bearer("key"), cookie, func(*http.Request) {}} {
					rec := g6dRequest(srv.Handler(""), route, cred)
					if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
						t.Errorf("%s [credential %d] = %d %q, want the G1 local 503", route, i, rec.Code, rec.Body.String())
					}
				}
			}
			warns := g6dWarnLines(logs)
			if len(warns) != 1 {
				t.Fatalf("auth-G6d WARN lines = %d, want exactly one at boot:\n%s", len(warns), logs)
			}
			if !strings.Contains(warns[0], authG6dGuardAbsent) {
				t.Errorf("unmounted WARN %q does not name the guard", warns[0])
			}
			assertNoG6dSecrets(t, "log", logs)
		})
	}
}

// TestBootWiresAuthG6dThroughBuild pins that build() mounts the G6d library
// when the G2 DSNs and the provider_probe DSN are in the environment.
func TestBootWiresAuthG6dThroughBuild(t *testing.T) {
	stubAuthPoolOpen(t)
	restoreOtelGlobal(t)
	bootFlag(t, true)
	t.Setenv(localAuthEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(authwrite.ProviderProbeDSNEnv, g6dProviderProbeTestDSN)
	t.Setenv(oidcBearerAudienceEnv, "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	if b.libraryAuth == nil || b.libraryAuth.g6d == nil {
		t.Fatal("build() did not mount the G6d library with the G2 and provider_probe DSNs set")
	}
	if rec := g6dRequest(b.handler, "POST /api/v0/auth/admin/provider-configs/{provider_config_id}/test-connection", func(*http.Request) {}); !libraryAnswered(rec) {
		t.Fatalf("POST test-connection through build() = %d %q, want the library 401", rec.Code, rec.Body.String())
	}
}
