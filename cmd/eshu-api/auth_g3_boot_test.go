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

// Auth-G3 L1 boot (eshu-hq/eshu-api#557): with the compute flag on, the G2
// chain built, and the admin_read pool configured, the boot builds a second
// coreserve NewCoreServeMux whose handlers read the admin_read pool and
// hands it to the G3 seam. Any other state mounts nothing, so the nine G3
// reads answer their legacy lanes (flag off) or the G1 local 503 (flag on).

// g3AdminReadTestDSN is a dead-port DSN on its own login: the pool opens
// lazily, so the boot never dials it.
const g3AdminReadTestDSN = "postgres://g3adm9q:g3admpw9q@127.0.0.1:1/g2db?sslmode=disable"

// g3SecretFragments must never appear in a log line or boot error.
var g3SecretFragments = []string{"g3admpw9q", "g3adm9q"}

// g3RoutePaths are the nine G3 reads.
var g3RoutePaths = []string{
	"/api/v0/auth/admin/api-tokens", "/api/v0/auth/admin/idp-group-mappings",
	"/api/v0/auth/admin/idp-providers", "/api/v0/auth/admin/role-assignments",
	"/api/v0/auth/admin/roles", "/api/v0/auth/local/invitations",
	"/api/v0/auth/admin/audit/events", "/api/v0/auth/admin/audit/summary",
	"/api/v0/auth/admin/sign-in-policy",
}

// g3TestPools opens lazy pools for the selected entries.
func g3TestPools(t *testing.T, session, audit, adminRead bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if adminRead {
		vars[authwrite.AdminReadDSNEnv] = g3AdminReadTestDSN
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

// g3WarnLines returns the auth-G3 unmounted WARN lines of a JSON log.
func g3WarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG3UnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

// assertG3Local503 requires the G1 local 503 on every G3 read and twin for
// each credential setter.
func assertG3Local503(t *testing.T, srv *api.Server, creds ...func(*http.Request)) {
	t.Helper()
	for _, path := range g3RoutePaths {
		for _, spelled := range []string{path, path + "/"} {
			for i, cred := range creds {
				req := httptest.NewRequest(http.MethodGet, spelled, nil)
				req.Header.Set("X-Correlation-ID", "corr-boot")
				cred(req)
				rec := httptest.NewRecorder()
				srv.Handler("").ServeHTTP(rec, req)
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
					t.Errorf("GET %s [credential %d] = %d %q, want the G1 local 503", spelled, i, rec.Code, rec.Body.String())
				}
			}
		}
	}
}

func assertNoG3Secrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoSecrets(t, what, text)
	for _, frag := range g3SecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG3BootAllPoolsMountsTheLibrary pins the mount: with all three
// pools set, every G3 read gets the library's own 401 (the dead-port
// scoped identity store cannot answer), never the legacy gate (the
// screaming core would fail the test), the boot logs no WARN, and the G2
// mux is a different handler.
func TestAuthG3BootAllPoolsMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g3TestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g3 == nil || lib.g2 == nil {
		t.Fatal("boot did not mount both the G2 and the G3 library")
	}
	if !strings.Contains(logs, `"auth_g3_mounted":true`) {
		t.Errorf("boot log %q lacks auth_g3_mounted=true", logs)
	}
	if warns := append(warnLines(logs), g3WarnLines(logs)...); len(warns) != 0 {
		t.Errorf("WARN lines with all pools set: %v", warns)
	}
	for _, path := range g3RoutePaths {
		if rec := g2Get(srv, path, "key"); !libraryUnavailable(rec) {
			t.Errorf("GET %s [key true] = %d (Retry-After=%q) %q, want the library 503 with Retry-After", path, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
		if rec := g2Get(srv, path, ""); !libraryAnswered(rec) {
			t.Errorf("GET %s [key false] = %d %q, want the library 401", path, rec.Code, rec.Body.String())
		}
	}
	assertNoG3Secrets(t, "log", logs)
}

// TestAuthG3BootWithoutAdminReadPoolMountsNothing pins the fail-closed
// states: no G3 mux, the G1 local 503 on every G3 read and twin, never the
// relay, and exactly one auth-G3 WARN at boot (none per request) naming
// every absent variable, never a value. The G2 lane is unaffected: with
// both G2 pools it still mounts.
func TestAuthG3BootWithoutAdminReadPoolMountsNothing(t *testing.T) {
	cases := []struct {
		name                      string
		key                       string
		session, audit, adminRead bool
		wantG2                    bool
		absent, present           []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.AdminReadDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.AdminReadDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "admin_read only", key: "key", adminRead: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.AdminReadDSNEnv, apiKeyEnvVar},
		},
		{
			name: "admin_read and session", key: "key", session: true, adminRead: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.AdminReadDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, adminRead: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.AdminReadDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
		{
			name: "admin_read absent, empty key", session: true, audit: true,
			absent: []string{authwrite.AdminReadDSNEnv, apiKeyEnvVar}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.adminRead {
				pools = g3TestPools(t, tc.session, tc.audit, tc.adminRead)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g3 != nil {
				t.Fatal("G3 mux built without its preconditions")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g3_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g3_mounted=false", logs.String())
			}
			cookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g3-boot-cookie"}) }
			assertG3Local503(t, srv, bearer("key"), cookie, func(*http.Request) {})
			warns := g3WarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G3 WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, g3RoutePaths...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG3Secrets(t, "log", logs.String())
		})
	}
}

// TestAuthG3BootRegistersPoolStats pins the admin_read pool gauges and its
// connect-failure rows on GET /metrics beside the two G2 pools: three
// pools x nine reasons, all zero before any failure.
func TestAuthG3BootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g3TestPools(t, true, true, true))
	if err != nil || lib.g3 == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G3 mounted %v)", err, lib != nil && lib.g3 != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	for _, want := range []string{
		`eshu_api_db_pool_max_open_connections{otel_scope_name="eshu-api/otelsdk"`,
		`pool="` + authG2SessionPoolLabel + `"`,
		`pool="` + authG2AuditPoolLabel + `"`,
		`pool="` + authG3AdminReadPoolLabel + `"`,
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
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG3AdminReadPoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("admin_read %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G3 mux shares the G2 counted appender", authAuditEventsMetric, n)
	}
	assertNoG3Secrets(t, "metrics", body)
}

// TestAuthG3ConnectFailuresCountAdminRead pins that the single connect
// observer covers the admin_read pool too: a 28P01 on it counts auth on its
// own series, and the G2 pools stay zero.
func TestAuthG3ConnectFailuresCountAdminRead(t *testing.T) {
	cfg, err := authwrite.LoadConfig(bootEnv(map[string]string{
		authwrite.SessionDSNEnv:   g2SessionTestDSN,
		authwrite.AuditDSNEnv:     g2AuditTestDSN,
		authwrite.AdminReadDSNEnv: "postgres://g3connadm:pw@/g2db?sslmode=disable&host=" + authRefusingPG(t),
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
	if err != nil || lib.g3 == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G3 mounted %v)", err, lib != nil && lib.g3 != nil)
	}
	db, _ := pools.DB(authwrite.AdminRead)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if c, err := db.Conn(ctx); err == nil {
		_ = c.Close()
		t.Fatal("admin_read connect succeeded, want an auth failure")
	}
	body := getMetrics(t, srv.Handler(""))
	if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG3AdminReadPoolLabel+`"`, `reason="auth"`); v != 1 {
		t.Errorf("admin_read auth failures = %v, want 1", v)
	}
	for _, label := range []string{authG2SessionPoolLabel, authG2AuditPoolLabel} {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+label+`"`, `reason="auth"`); v != 0 {
			t.Errorf("%s auth failures = %v, want 0", label, v)
		}
	}
}

// TestBootWiresAuthG3ThroughBuild pins that build() mounts the G3 library
// when all three DSNs are in the environment.
func TestBootWiresAuthG3ThroughBuild(t *testing.T) {
	stubAuthPoolOpen(t)
	restoreOtelGlobal(t)
	bootFlag(t, true)
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(authwrite.AdminReadDSNEnv, g3AdminReadTestDSN)
	t.Setenv(oidcBearerAudienceEnv, "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	if b.libraryAuth == nil || b.libraryAuth.g3 == nil {
		t.Fatal("build() did not mount the G3 library with all three DSNs set")
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/admin/roles", nil)
	req.Header.Set("Authorization", "Bearer key")
	b.handler.ServeHTTP(rec, req)
	if !libraryUnavailable(rec) {
		t.Fatalf("GET admin/roles through build() = %d (Retry-After=%q) %q, want the library 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
}

// TestAuthG3UnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to the
// seam's own route list (api.AuthG3Routes), the single source of truth for
// the nine G3 reads: every seam route appears in the WARN text, once, and the
// WARN names no other route.
func TestAuthG3UnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	warnAuthG3Unmounted(log, []string{"ESHU_API_AUTH_ADMIN_READ_DSN"})
	text := buf.String()
	routes := api.AuthG3Routes()
	if len(routes) != 9 {
		t.Fatalf("seam routes = %d, want the nine G3 reads", len(routes))
	}
	for _, route := range routes {
		if got := strings.Count(text, route); got != 1 {
			t.Errorf("WARN names %q %d times, want once", route, got)
		}
	}
	// The WARN lists "GET <path>" entries; no entry may be outside the seam set.
	listed := strings.Count(text, "GET /api/")
	if listed != len(routes) {
		t.Errorf("WARN lists %d GET entries, want %d", listed, len(routes))
	}
}
