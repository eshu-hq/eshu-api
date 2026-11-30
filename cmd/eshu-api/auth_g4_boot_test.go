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

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Auth-G4 L1 boot (eshu-hq/eshu-api#569): with the compute flag on, the G2
// chain built, and the session_write pool configured, the boot builds a
// coreserve NewCoreServeMux whose handlers write the session_write pool and
// hands it to the G4 seam. Any other state mounts nothing, so the seven G4
// routes answer their d8 lane (flag off) or the G1 local 503 (flag on).

// g4SessionWriteTestDSN is a dead-port DSN on its own login: the pool
// opens lazily, so the boot never dials it.
const g4SessionWriteTestDSN = "postgres://g4sw9q:g4swpw9q@127.0.0.1:1/g2db?sslmode=disable"

// g4SecretFragments must never appear in a log line or boot error.
var g4SecretFragments = []string{"g4swpw9q", "g4sw9q"}

// g4TestPools opens lazy pools for the selected entries.
func g4TestPools(t *testing.T, session, audit, sessionWrite bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if sessionWrite {
		vars[authwrite.SessionWriteDSNEnv] = g4SessionWriteTestDSN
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

// g4WarnLines returns the auth-G4 unmounted WARN lines of a JSON log.
func g4WarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG4UnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

// g4Request serves one G4 route (wildcards filled) through the full chain.
func g4Request(h http.Handler, route string, cred func(*http.Request)) *httptest.ResponseRecorder {
	method, path, _ := strings.Cut(route, " ")
	path = strings.ReplaceAll(path, "{token_id}", "tok-boot")
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Correlation-ID", "corr-boot")
	cred(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// assertG4Local503 requires the G1 local 503 on every G4 route for each
// credential setter.
func assertG4Local503(t *testing.T, srv *api.Server, creds ...func(*http.Request)) {
	t.Helper()
	for _, route := range api.AuthG4Routes() {
		for i, cred := range creds {
			rec := g4Request(srv.Handler(""), route, cred)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
				t.Errorf("%s [credential %d] = %d %q, want the G1 local 503", route, i, rec.Code, rec.Body.String())
			}
		}
	}
}

func assertNoG4Secrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoSecrets(t, what, text)
	for _, frag := range g4SecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG4BootAllPoolsMountsTheLibrary pins the mount: with the G2 pools
// and the session_write pool set, every G4 route answers a credential-less
// call with the library's own 401, never the d8 gate (the screaming core
// would fail the test), the boot logs no G4 WARN, and the G4 mux is its
// own handler.
func TestAuthG4BootAllPoolsMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g4TestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g4 == nil || lib.g2 == nil {
		t.Fatal("boot did not mount both the G2 and the G4 library")
	}
	if !strings.Contains(logs, `"auth_g4_mounted":true`) {
		t.Errorf("boot log %q lacks auth_g4_mounted=true", logs)
	}
	if warns := append(warnLines(logs), g4WarnLines(logs)...); len(warns) != 0 {
		t.Errorf("WARN lines with the G4 pools set: %v", warns)
	}
	for _, route := range api.AuthG4Routes() {
		if rec := g4Request(srv.Handler(""), route, func(*http.Request) {}); !libraryAnswered(rec) {
			t.Errorf("%s [no credential] = %d %q, want the library 401", route, rec.Code, rec.Body.String())
		}
	}
	assertNoG4Secrets(t, "log", logs)
}

// TestAuthG4BootWithoutSessionWritePoolMountsNothing pins the fail-closed
// states: no G4 mux, the G1 local 503 on every G4 route, never the relay,
// and exactly one auth-G4 WARN at boot (none per request) naming every
// absent variable, never a value. The G2 lane is unaffected.
func TestAuthG4BootWithoutSessionWritePoolMountsNothing(t *testing.T) {
	cases := []struct {
		name                         string
		key                          string
		session, audit, sessionWrite bool
		wantG2                       bool
		absent, present              []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.SessionWriteDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.SessionWriteDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "session_write only", key: "key", sessionWrite: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.SessionWriteDSNEnv, apiKeyEnvVar},
		},
		{
			name: "session_write and session", key: "key", session: true, sessionWrite: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.SessionWriteDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, sessionWrite: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.SessionWriteDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.sessionWrite {
				pools = g4TestPools(t, tc.session, tc.audit, tc.sessionWrite)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g4 != nil {
				t.Fatal("G4 mux built without its preconditions")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g4_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g4_mounted=false", logs.String())
			}
			cookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g4-boot-cookie"}) }
			assertG4Local503(t, srv, bearer("key"), cookie, func(*http.Request) {})
			warns := g4WarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G4 WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, api.AuthG4Routes()...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG4Secrets(t, "log", logs.String())
		})
	}
}

// TestAuthG4BootRegistersPoolStats pins the session_write pool gauges and
// its connect-failure rows on GET /metrics beside the G2 pools (three
// pools x nine reasons, all zero), and that the G4 wiring audit decorator
// shares the one audit counter (two rows, not four).
func TestAuthG4BootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g4TestPools(t, true, true, true))
	if err != nil || lib.g4 == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G4 mounted %v)", err, lib != nil && lib.g4 != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	for _, want := range []string{
		`eshu_api_db_pool_max_open_connections{otel_scope_name="eshu-api/otelsdk"`,
		`pool="` + authG2SessionPoolLabel + `"`,
		`pool="` + authG2AuditPoolLabel + `"`,
		`pool="` + authG4SessionWritePoolLabel + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /metrics lacks %q", want)
		}
	}
	reasons := authwrite.ConnectReasons()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), 3*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d", otelsdk.ConnectFailuresMetric, got, want)
	}
	for _, r := range reasons {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG4SessionWritePoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("session_write %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G4 audit decorator shares the G2 counter", authAuditEventsMetric, n)
	}
	assertNoG4Secrets(t, "metrics", body)
}

// TestAuthG4ConnectFailuresCountSessionWrite pins that the single connect
// observer covers the session_write pool too: a 28P01 on it counts auth on
// its own series, and the G2 pools stay zero.
func TestAuthG4ConnectFailuresCountSessionWrite(t *testing.T) {
	cfg, err := authwrite.LoadConfig(bootEnv(map[string]string{
		authwrite.SessionDSNEnv:      g2SessionTestDSN,
		authwrite.AuditDSNEnv:        g2AuditTestDSN,
		authwrite.SessionWriteDSNEnv: "postgres://g4connsw:pw@/g2db?sslmode=disable&host=" + authRefusingPG(t),
	}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), pools)
	if err != nil || lib.g4 == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G4 mounted %v)", err, lib != nil && lib.g4 != nil)
	}
	db, _ := pools.DB(authwrite.SessionWrite)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if c, err := db.Conn(ctx); err == nil {
		_ = c.Close()
		t.Fatal("session_write connect succeeded, want an auth failure")
	}
	body := getMetrics(t, srv.Handler(""))
	if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG4SessionWritePoolLabel+`"`, `reason="auth"`); v != 1 {
		t.Errorf("session_write auth failures = %v, want 1", v)
	}
	for _, label := range []string{authG2SessionPoolLabel, authG2AuditPoolLabel} {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+label+`"`, `reason="auth"`); v != 0 {
			t.Errorf("%s auth failures = %v, want 0", label, v)
		}
	}
}

// TestBootWiresAuthG4ThroughBuild pins that build() mounts the G4 library
// when the G2 DSNs and the session_write DSN are in the environment.
func TestBootWiresAuthG4ThroughBuild(t *testing.T) {
	stubAuthPoolOpen(t)
	restoreOtelGlobal(t)
	bootFlag(t, true)
	t.Setenv(localAuthEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(authwrite.SessionWriteDSNEnv, g4SessionWriteTestDSN)
	t.Setenv(oidcBearerAudienceEnv, "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	if b.libraryAuth == nil || b.libraryAuth.g4 == nil {
		t.Fatal("build() did not mount the G4 library with the G2 and session_write DSNs set")
	}
	if rec := g4Request(b.handler, "DELETE /api/v0/auth/browser-session", func(*http.Request) {}); !libraryAnswered(rec) {
		t.Fatalf("DELETE browser-session through build() = %d %q, want the library 401", rec.Code, rec.Body.String())
	}
}

// TestAuthG4UnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to the
// seam's own route list (api.AuthG4Routes): every seam route appears once,
// and the WARN names no other /api/ route.
func TestAuthG4UnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	warnAuthG4Unmounted(slog.New(slog.NewTextHandler(&buf, nil)), []string{authwrite.SessionWriteDSNEnv})
	text := buf.String()
	routes := api.AuthG4Routes()
	if len(routes) != 7 {
		t.Fatalf("seam routes = %d, want the seven G4 routes", len(routes))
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
