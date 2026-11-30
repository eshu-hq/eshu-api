// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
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

// Auth-G6b L1 boot (eshu-hq/eshu-api#597): with the compute flag on, the
// G2 chain built, and the provider_write pool configured, the boot builds
// a coreserve NewCoreServeMux whose handlers write the provider_write pool
// and hands it to the G6 seam. Any other state mounts nothing, so the four
// G6b routes answer their legacy lane (flag off) or the G1 local 503 (flag
// on).

// g6bProviderWriteTestDSN is a dead-port DSN on its own login: the pool
// opens lazily, so the boot never dials it.
const g6bProviderWriteTestDSN = "postgres://g6bpw7k:g6bpwpw7k@127.0.0.1:1/g2db?sslmode=disable"

// g6bSecretFragments must never appear in a log line or boot error.
var g6bSecretFragments = []string{"g6bpwpw7k", "g6bpw7k"}

// g6bTestPools opens lazy pools for the selected entries.
func g6bTestPools(t *testing.T, session, audit, providerWrite bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if providerWrite {
		vars[authwrite.ProviderWriteDSNEnv] = g6bProviderWriteTestDSN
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

// g6bWarnLines returns the auth-G6b unmounted WARN lines of a JSON log.
func g6bWarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG6bUnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

// g6bRequest serves one G6b route (wildcards filled) with an empty JSON
// body through the full chain.
func g6bRequest(h http.Handler, route string, cred func(*http.Request)) *httptest.ResponseRecorder {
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

func assertNoG6bSecrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoSecrets(t, what, text)
	for _, frag := range g6bSecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG6bBootMountsTheLibrary pins the mount: with the G2 pools and the
// provider_write pool set, every G6b route answers a credential-less call
// with the library's own 401 (the screaming core would fail the test), the
// boot logs no G6b WARN and auth_g6b_mounted=true, the wiring line names
// auth-G6b, and no other G6 class mux is built.
func TestAuthG6bBootMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g6bTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil || lib.g6b == nil {
		t.Fatal("boot did not mount both the G2 and the G6b library")
	}
	if lib.g6a != nil || lib.g6c != nil || lib.g6d != nil {
		t.Fatal("the G6b boot built another G6 class mux")
	}
	if !strings.Contains(logs, `"auth_g6b_mounted":true`) || !strings.Contains(logs, "auth-G6b routes are mounted") {
		t.Errorf("boot log %q lacks auth_g6b_mounted=true and the mounted wave", logs)
	}
	if warns := g6bWarnLines(logs); len(warns) != 0 {
		t.Errorf("auth-G6b WARN lines with the provider_write pool set: %v", warns)
	}
	for _, route := range api.AuthG6bRoutes() {
		rec := g6bRequest(srv.Handler(""), route, func(*http.Request) {})
		if !libraryAnswered(rec) {
			t.Errorf("%s [no credential] = %d %q, want the library 401", route, rec.Code, rec.Body.String())
		}
	}
	assertNoG6bSecrets(t, "log", logs)
}

// TestAuthG6bBootWithoutPoolMountsNothing pins the fail-closed states: no
// G6b mux, the G1 local 503 on every G6b route, never the relay, and
// exactly one auth-G6b WARN at boot (none per request) naming every absent
// variable, never a value. The G2 lane is unaffected.
func TestAuthG6bBootWithoutPoolMountsNothing(t *testing.T) {
	cases := []struct {
		name                          string
		key                           string
		session, audit, providerWrite bool
		wantG2                        bool
		absent, present               []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.ProviderWriteDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.ProviderWriteDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "provider_write only", key: "key", providerWrite: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.ProviderWriteDSNEnv, apiKeyEnvVar},
		},
		{
			name: "provider_write and session", key: "key", session: true, providerWrite: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.ProviderWriteDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, providerWrite: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.ProviderWriteDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.providerWrite {
				pools = g6bTestPools(t, tc.session, tc.audit, tc.providerWrite)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g6b != nil {
				t.Fatal("G6b mux built without its preconditions")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g6b_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g6b_mounted=false", logs.String())
			}
			cookie := func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g6b-boot-cookie"})
			}
			for _, route := range api.AuthG6bRoutes() {
				for i, cred := range []func(*http.Request){bearer("key"), cookie, func(*http.Request) {}} {
					rec := g6bRequest(srv.Handler(""), route, cred)
					if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
						t.Errorf("%s [credential %d] = %d %q, want the G1 local 503", route, i, rec.Code, rec.Body.String())
					}
				}
			}
			warns := g6bWarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G6b WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, api.AuthG6bRoutes()...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG6bSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG6bBootRegistersPoolStats pins the provider_write pool gauges and
// its connect-failure rows on GET /metrics beside the G2 pools (three pools
// x nine reasons, all zero), and that the G6b wiring audit decorator
// shares the one audit counter (two rows, not four).
func TestAuthG6bBootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g6bTestPools(t, true, true, true))
	if err != nil || lib.g6b == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G6b mounted %v)", err, lib != nil && lib.g6b != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	if !strings.Contains(body, `pool="`+authG6bProviderWritePoolLabel+`"`) {
		t.Errorf("GET /metrics lacks the %s pool", authG6bProviderWritePoolLabel)
	}
	reasons := authwrite.ConnectReasons()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), 3*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d", otelsdk.ConnectFailuresMetric, got, want)
	}
	for _, r := range reasons {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG6bProviderWritePoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("provider_write %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G6b audit decorator shares the G2 counter", authAuditEventsMetric, n)
	}
	assertNoG6bSecrets(t, "metrics", body)
}

// TestAuthG6bAuditAppendSurvivesExpiredRequest pins the G6b wiring's
// GovernanceAudit (G6/G7 ruling section 7): it is the G4 decorator over
// the AUDIT pool (never the provider_write pool), sharing the chain's
// counter, and an append handed an already expired request context still
// runs on a live context bounded by core's 500ms and is counted.
func TestAuthG6bAuditAppendSurvivesExpiredRequest(t *testing.T) {
	_, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g6bTestPools(t, true, true, true))
	if err != nil || lib.chain == nil {
		t.Fatalf("applyAuthComputeWith() = %v (chain %v)", err, lib != nil && lib.chain != nil)
	}
	pools := g6bTestPools(t, true, true, true)
	store, err := authG6bAuditStore(lib, authLibraryInputs{pools: pools, log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("authG6bAuditStore: %v", err)
	}
	shared := lib.chain.audit.(*countingAuditAppender)
	if store.counted.counter != shared.counter {
		t.Fatal("the G6b audit decorator does not share the chain's audit counter")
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
	if _, err := authG6bAuditStore(lib, authLibraryInputs{pools: g6bTestPools(t, true, false, true), log: slog.New(slog.DiscardHandler)}); err == nil {
		t.Fatal("authG6bAuditStore without the audit pool = nil error, want a refusal")
	}
}

// TestAuthG6bUnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to
// the seam's own route list (api.AuthG6bRoutes): every route appears once,
// and the WARN names no other /api/ route (not enable or test-connection).
func TestAuthG6bUnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	warnAuthG6bUnmounted(slog.New(slog.NewTextHandler(&buf, nil)), []string{authwrite.ProviderWriteDSNEnv})
	text := buf.String()
	routes := api.AuthG6bRoutes()
	if len(routes) != 4 {
		t.Fatalf("seam routes = %d, want the four G6b routes", len(routes))
	}
	for _, route := range routes {
		if got := strings.Count(text, route+","); got+strings.Count(text, route+" answer") != 1 {
			t.Errorf("WARN names %q %d times, want once", route, got)
		}
	}
	if listed := strings.Count(text, " /api/"); listed != len(routes) {
		t.Errorf("WARN lists %d /api/ entries, want %d", listed, len(routes))
	}
	for _, other := range []string{"/enable", "/test-connection"} {
		if strings.Contains(text, other) {
			t.Errorf("WARN names %s, a G6d route", other)
		}
	}
}

// TestBootWiresAuthG6bThroughBuild pins that build() mounts the G6b library
// when the G2 DSNs and the provider_write DSN are in the environment.
func TestBootWiresAuthG6bThroughBuild(t *testing.T) {
	stubAuthPoolOpen(t)
	restoreOtelGlobal(t)
	bootFlag(t, true)
	t.Setenv(localAuthEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(authwrite.ProviderWriteDSNEnv, g6bProviderWriteTestDSN)
	t.Setenv(oidcBearerAudienceEnv, "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	if b.libraryAuth == nil || b.libraryAuth.g6b == nil {
		t.Fatal("build() did not mount the G6b library with the G2 and provider_write DSNs set")
	}
	if rec := g6bRequest(b.handler, "POST /api/v0/auth/admin/provider-configs/{provider_config_id}/disable", func(*http.Request) {}); !libraryAnswered(rec) {
		t.Fatalf("POST disable through build() = %d %q, want the library 401", rec.Code, rec.Body.String())
	}
}
