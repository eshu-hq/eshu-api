// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Auth-G5a L1 boot (eshu-hq/eshu-api#581, G5 ruling sections 7 and 10):
// with the compute flag on, the G2 chain built, and the identity_login pool
// configured, the boot builds a coreserve NewCoreServeMux whose handlers
// run on the identity_login pool and hands it to the G5 seam. Any other
// state mounts nothing, so the five G5a routes answer their d8 lane (flag
// off) or the G1 local 503 (flag on).

// g5aIdentityLoginTestDSN is a dead-port DSN on its own login: the pool
// opens lazily, so the boot never dials it.
const g5aIdentityLoginTestDSN = "postgres://g5al9q:g5alpw9q@127.0.0.1:1/g2db?sslmode=disable"

// g5aSecretFragments must never appear in a log line or boot error.
var g5aSecretFragments = []string{"g5alpw9q", "g5al9q"}

// g5aTestPools opens lazy pools for the selected entries.
func g5aTestPools(t *testing.T, session, audit, identityLogin bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if identityLogin {
		vars[authwrite.IdentityLoginDSNEnv] = g5aIdentityLoginTestDSN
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

// g5aWarnLines returns the auth-G5a unmounted WARN lines of a JSON log.
func g5aWarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG5aUnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

// g5aRequest serves one G5a route through the full chain with an empty
// body.
func g5aRequest(h http.Handler, route string, cred func(*http.Request)) *httptest.ResponseRecorder {
	method, path, _ := strings.Cut(route, " ")
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Correlation-ID", "corr-boot")
	cred(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// g5aLibraryAnswered reports whether rec is the library's own answer to a
// credential-less, body-less call on route: the TOTP pair answers the
// library 401 (no "details" member), the three public routes the
// library's own 400 for the missing JSON body. The d8 lane would reach
// the screaming core instead.
func g5aLibraryAnswered(route string, rec *httptest.ResponseRecorder) bool {
	switch route {
	case "POST /api/v0/auth/local/login":
		return rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "invalid local identity login request")
	case "POST /api/v0/auth/local/password/rotate":
		return rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "invalid local identity password rotation request")
	case "POST /api/v0/auth/local/break-glass/session":
		return rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "invalid local identity break-glass session request")
	}
	return libraryAnswered(rec)
}

func assertNoG5aSecrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoG4Secrets(t, what, text)
	for _, frag := range g5aSecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG5aBootAllPoolsMountsTheLibrary pins the mount: with the G2
// pools and the identity_login pool set, every G5a route answers a
// credential-less, body-less call with the library's own answer, never
// the d8 lane (the screaming core would fail the test), the boot logs no
// G5a WARN, the info line carries auth_g5a_mounted=true, and auth-G5a is a
// mounted wave.
func TestAuthG5aBootAllPoolsMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g5aTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g5a == nil || lib.g2 == nil {
		t.Fatal("boot did not mount both the G2 and the G5a library")
	}
	if !strings.Contains(logs, `"auth_g5a_mounted":true`) || !slices.Contains(lib.mountedWaves(), "auth-G5a") {
		t.Errorf("boot log %q lacks auth_g5a_mounted=true, or mountedWaves() = %v lacks auth-G5a", logs, lib.mountedWaves())
	}
	if warns := g5aWarnLines(logs); len(warns) != 0 {
		t.Errorf("G5a WARN lines with the identity_login pool set: %v", warns)
	}
	for _, route := range api.AuthG5aRoutes() {
		if rec := g5aRequest(srv.Handler(""), route, func(*http.Request) {}); !g5aLibraryAnswered(route, rec) {
			t.Errorf("%s [no credential] = %d %q, want the library's own answer", route, rec.Code, rec.Body.String())
		}
	}
	assertNoG5aSecrets(t, "log", logs)
}

// TestAuthG5aBootWithoutPoolMountsNothing pins the fail-closed states: no
// G5a mux, the G1 local 503 on every G5a route for every credential,
// never the relay, and exactly one auth-G5a WARN at boot (none per
// request) naming every absent variable, never a value. The G2 lane is
// unaffected.
func TestAuthG5aBootWithoutPoolMountsNothing(t *testing.T) {
	cases := []struct {
		name                          string
		key                           string
		session, audit, identityLogin bool
		wantG2                        bool
		absent, present               []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.IdentityLoginDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.IdentityLoginDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "identity_login only", key: "key", identityLogin: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.IdentityLoginDSNEnv, apiKeyEnvVar},
		},
		{
			name: "identity_login and session", key: "key", session: true, identityLogin: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.IdentityLoginDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, identityLogin: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.IdentityLoginDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.identityLogin {
				pools = g5aTestPools(t, tc.session, tc.audit, tc.identityLogin)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g5a != nil {
				t.Fatal("G5a mux built without its preconditions")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g5a_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g5a_mounted=false", logs.String())
			}
			cookie := func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g5a-boot-cookie"})
				r.Header.Set("X-Eshu-CSRF", "csrf-g5a-boot-cookie")
			}
			for _, route := range api.AuthG5aRoutes() {
				for i, cred := range []func(*http.Request){bearer("key"), cookie, func(*http.Request) {}} {
					rec := g5aRequest(srv.Handler(""), route, cred)
					if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
						t.Errorf("%s [credential %d] = %d %q, want the G1 local 503", route, i, rec.Code, rec.Body.String())
					}
				}
			}
			warns := g5aWarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G5a WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, api.AuthG5aRoutes()...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG5aSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG5aBootRegistersPoolStats pins the identity_login pool gauges and
// its connect-failure rows on GET /metrics beside the G2 pools (three
// pools x every reason, all zero), and that the G5a wiring audit decorator
// shares the one audit counter (two rows, not four).
func TestAuthG5aBootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g5aTestPools(t, true, true, true))
	if err != nil || lib.g5a == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G5a mounted %v)", err, lib != nil && lib.g5a != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	for _, want := range []string{
		`pool="` + authG2SessionPoolLabel + `"`,
		`pool="` + authG2AuditPoolLabel + `"`,
		`pool="` + authG5aIdentityLoginPoolLabel + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /metrics lacks %q", want)
		}
	}
	if authG5aIdentityLoginPoolLabel != "auth_library_identity_login" {
		t.Errorf("identity_login pool label = %q, want auth_library_identity_login", authG5aIdentityLoginPoolLabel)
	}
	reasons := authwrite.ConnectReasons()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), 3*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d", otelsdk.ConnectFailuresMetric, got, want)
	}
	for _, r := range reasons {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG5aIdentityLoginPoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("identity_login %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G5a audit decorator shares the G2 counter", authAuditEventsMetric, n)
	}
	assertNoG5aSecrets(t, "metrics", body)
}

// TestAuthG5aUnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to
// the seam's own route list (api.AuthG5aRoutes): every seam route appears
// once, and the WARN names no other /api/ route.
func TestAuthG5aUnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	warnAuthG5aUnmounted(slog.New(slog.NewTextHandler(&buf, nil)), []string{authwrite.IdentityLoginDSNEnv})
	text := buf.String()
	routes := api.AuthG5aRoutes()
	if len(routes) != 5 {
		t.Fatalf("seam routes = %d, want the five G5a routes", len(routes))
	}
	for _, route := range routes {
		if got := strings.Count(text, route+","); got+strings.Count(text, route+" answer") != 1 {
			t.Errorf("WARN names %q %d times, want once", route, got)
		}
	}
	if listed := strings.Count(text, " /api/"); listed != len(routes) {
		t.Errorf("WARN lists %d /api/ entries, want %d", listed, len(routes))
	}
}
