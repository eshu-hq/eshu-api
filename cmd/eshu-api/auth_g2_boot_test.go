// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Auth-G2 L1 boot (eshu-hq/eshu-api#514): with the compute flag on and
// BOTH auth library pools configured, the boot builds one coreserve
// NewCoreServeMux over the session and audit pools and hands it to the
// G2 seam. Any other state mounts nothing, so the G2 routes answer the
// d8 lane (flag off) or the G1 local 503 (flag on).

// Dead-port DSNs on two distinct logins: the pools open lazily, so the
// boot never dials them.
const (
	g2SessionTestDSN = "postgres://g2sess9q:g2sesspw9q@127.0.0.1:1/g2db?sslmode=disable"
	g2AuditTestDSN   = "postgres://g2aud9q:g2audpw9q@127.0.0.1:1/g2db?sslmode=disable"
)

// g2SecretFragments must never appear in a log line or boot error.
var g2SecretFragments = []string{"g2sesspw9q", "g2audpw9q", "g2sess9q", "g2aud9q", "127.0.0.1:1"}

// g2TestPools opens lazy pools for the selected entries.
func g2TestPools(t *testing.T, session, audit bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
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

// g2BootEnv is the flag-ON environment with a valid DEK.
func g2BootEnv(t *testing.T, extra map[string]string) map[string]string {
	t.Helper()
	vars := map[string]string{api.AuthComputeEnvVar: "1", "ESHU_AUTH_SECRET_ENC_KEY": testDEK(t)}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

// g2Apply runs the flag-ON boot step with pools and returns the server,
// the library holder, and the boot log.
func g2Apply(t *testing.T, core string, vars map[string]string, pools *authwrite.Pools) (*api.Server, *libraryAuth, string, error) {
	t.Helper()
	srv, lib, logs, err := g2ApplyKey(t, core, "key", vars, pools)
	return srv, lib, logs.String(), err
}

// g2ApplyKey is g2Apply with the shared key chosen by the caller. The
// server's request telemetry logs to the same buffer as the boot, so a
// caller can prove a boot-time line is not repeated per request.
func g2ApplyKey(t *testing.T, core, key string, vars map[string]string, pools *authwrite.Pools) (*api.Server, *libraryAuth, *bytes.Buffer, error) {
	t.Helper()
	restoreOtelGlobal(t)
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	srv := api.NewServer(core, key).WithTelemetry(api.NewTelemetry(log))
	lib, err := applyAuthComputeWith(srv, bootEnv(vars), key, pools, log)
	shutdownLibraryAuth(t, lib)
	return srv, lib, logs, err
}

// warnLines returns the WARN-or-above lines of a JSON log.
func warnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) || strings.Contains(line, `"level":"ERROR"`) {
			out = append(out, line)
		}
	}
	return out
}

// g2RoutePaths are the three G2 reads.
var g2RoutePaths = []string{"/api/v0/auth/browser-session", "/api/v0/auth/sessions", "/api/v0/auth/profile"}

// assertOneUnmountedWarn requires exactly one WARN in logs, the
// unmounted notice, naming every variable in absent and the three
// routes' local 503, and naming none of the variables in present.
func assertOneUnmountedWarn(t *testing.T, logs string, absent, present []string) {
	t.Helper()
	warns := warnLines(logs)
	if len(warns) != 1 {
		t.Fatalf("WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs)
	}
	line := warns[0]
	for _, want := range append(append([]string{"auth-G2 routes are not mounted", "local 503"}, g2RoutePaths...), absent...) {
		if !strings.Contains(line, want) {
			t.Errorf("unmounted WARN %q lacks %q", line, want)
		}
	}
	for _, name := range present {
		if strings.Contains(line, name) {
			t.Errorf("unmounted WARN %q names %s, which is set", line, name)
		}
	}
}

// assertLocal503 requires the G1 local 503 on every G2 read for each
// credential setter.
func assertLocal503(t *testing.T, srv *api.Server, creds ...func(*http.Request)) {
	t.Helper()
	for _, path := range g2RoutePaths {
		for i, cred := range creds {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("X-Correlation-ID", "corr-boot")
			cred(req)
			rec := httptest.NewRecorder()
			srv.Handler("").ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
				t.Errorf("GET %s [credential %d] = %d %q, want the G1 local 503", path, i, rec.Code, rec.Body.String())
			}
		}
	}
}

// g2Get serves one G2 read through the full handler chain.
func g2Get(srv *api.Server, path, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("X-Correlation-ID", "corr-boot")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	srv.Handler("").ServeHTTP(rec, req)
	return rec
}

func assertNoSecrets(t *testing.T, what, text string) {
	t.Helper()
	for _, frag := range g2SecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// libraryAnswered reports whether rec is the library's 401: the library
// writes no "details" member, while the dest d8 lane's 401 always names
// details.reason. With the pools on a dead port, the library's scoped
// identity store cannot answer, so every bearer and cookie gets that 401.
func libraryAnswered(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusUnauthorized && !strings.Contains(rec.Body.String(), `"details"`) &&
		strings.Contains(rec.Body.String(), `"error_code":"unauthenticated"`)
}

// TestAuthG2BootBothPoolsMountsTheLibrary pins the mount: the shared key
// and a credential-less call on a G2 read get the library's own 401,
// never the d8 write-through (the screaming core would fail the test) or
// the dest 401, and the positive control shows the dest 401 differs.
func TestAuthG2BootBothPoolsMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g2TestPools(t, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil {
		t.Fatal("library holder has no G2 mux with both pools configured")
	}
	for _, bearer := range []string{"key", ""} {
		if rec := g2Get(srv, "/api/v0/auth/browser-session", bearer); !libraryAnswered(rec) {
			t.Fatalf("GET browser-session bearer=%q = %d %q, want the library 401", bearer, rec.Code, rec.Body.String())
		}
	}
	if control := g2Get(api.NewServer(core.URL, "key"), "/api/v0/auth/browser-session", ""); libraryAnswered(control) {
		t.Fatalf("positive control: the dest 401 %q is indistinguishable from the library's", control.Body.String())
	}
	if !strings.Contains(logs, `"auth_g2_mounted":true`) {
		t.Errorf("boot log %q lacks auth_g2_mounted=true", logs)
	}
	assertNoSecrets(t, "boot log", logs)
}

// TestAuthG2BootWithoutBothPoolsMountsNothing pins the fail-closed
// partial and empty states: no mux, the G1 local 503 on every G2 read,
// and, with the flag on, exactly one WARN at boot (none per request)
// naming every absent variable (never a value), zero DSNs included: an
// image at this commit turns the three routes that relay today into
// 503s, so an operator must see it.
func TestAuthG2BootWithoutBothPoolsMountsNothing(t *testing.T) {
	cases := []struct {
		name            string
		session, audit  bool
		absent, present []string
	}{
		{name: "none", absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}},
		{name: "session only", session: true, absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.SessionDSNEnv}},
		{name: "audit only", audit: true, absent: []string{authwrite.SessionDSNEnv}, present: []string{authwrite.AuditDSNEnv}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit {
				pools = g2TestPools(t, tc.session, tc.audit)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, "key", g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g2 != nil {
				t.Fatal("G2 mux built without both pools")
			}
			if !strings.Contains(logs.String(), `"auth_g2_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g2_mounted=false", logs.String())
			}
			assertLocal503(t, srv, bearer("key"), func(*http.Request) {})
			if rec := g2Get(srv, "/api/v0/auth/sessions/", "key"); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("GET sessions/ = %d, want the G1 local 503", rec.Code)
			}
			assertOneUnmountedWarn(t, logs.String(), tc.absent, tc.present)
			assertNoSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG2BootRequiresAnEnforcingKey pins the A2 guard: with an empty
// ESHU_API_KEY and no scoped-token file the library chain reports no
// enforcement source, and a mux built on it would open dev-mode reads
// (a valid cookie gets 200 where the flag-off D8 gate, failing closed on
// the empty key, answers 401). The boot leaves G2 unmounted, the routes
// answer the local 503, and one WARN names ESHU_API_KEY (never a value).
// The positive leg proves a key-set boot on the same pools still mounts.
func TestAuthG2BootRequiresAnEnforcingKey(t *testing.T) {
	cookieCred := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g2-boot-cookie"}) }
	t.Run("empty key", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		srv, lib, logs, err := g2ApplyKey(t, core.URL, "", g2BootEnv(t, nil), g2TestPools(t, true, true))
		if err != nil {
			t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
		}
		if lib.g2 != nil {
			t.Fatal("G2 mux built with no enforcement source")
		}
		if !strings.Contains(logs.String(), `"auth_g2_mounted":false`) {
			t.Errorf("boot log %q lacks auth_g2_mounted=false", logs.String())
		}
		assertLocal503(t, srv, cookieCred, func(*http.Request) {})
		assertOneUnmountedWarn(t, logs.String(), []string{apiKeyEnvVar}, []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv})
		assertNoSecrets(t, "log", logs.String())
	})
	t.Run("key set", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		srv, lib, logs, err := g2ApplyKey(t, core.URL, "key", g2BootEnv(t, nil), g2TestPools(t, true, true))
		if err != nil {
			t.Fatalf("applyAuthComputeWith() = %v", err)
		}
		if lib.g2 == nil {
			t.Fatal("key-set boot did not mount the G2 library")
		}
		// Checked before any request: the denial's audit append on the
		// dead-port pool logs its own WARN.
		if warns := warnLines(logs.String()); len(warns) != 0 {
			t.Fatalf("key-set boot warned: %v", warns)
		}
		if rec := g2Get(srv, "/api/v0/auth/browser-session", ""); !libraryAnswered(rec) {
			t.Fatalf("key-set GET browser-session = %d %q, want the library 401", rec.Code, rec.Body.String())
		}
	})
}

// TestAuthG2BootRefusesOIDCBearerAudience keeps the OIDC bearer class
// dark: with both pools set, an OIDC bearer audience refuses the boot,
// naming the variable, and the built telemetry is shut down.
func TestAuthG2BootRefusesOIDCBearerAudience(t *testing.T) {
	_, lib, logs, err := g2Apply(t, "https://core:8443",
		g2BootEnv(t, map[string]string{oidcBearerAudienceEnv: "https://eshu.example/mcp"}), g2TestPools(t, true, true))
	if err == nil || lib != nil {
		t.Fatalf("applyAuthComputeWith() = (%v, %v), want a refusal", lib, err)
	}
	if !strings.Contains(err.Error(), oidcBearerAudienceEnv) || !strings.Contains(err.Error(), api.AuthComputeEnvVar) {
		t.Fatalf("refusal %q must name %s and %s", err, oidcBearerAudienceEnv, api.AuthComputeEnvVar)
	}
	if strings.Contains(err.Error(), "eshu.example") {
		t.Fatalf("refusal %q carries the variable's value", err)
	}
	assertNoSecrets(t, "boot error", err.Error())
	assertNoSecrets(t, "boot log", logs)
}

// TestAuthG2BootRegistersPoolStats pins the pool gauges and the audit
// counter baseline on GET /metrics.
func TestAuthG2BootRegistersPoolStats(t *testing.T) {
	srv, _, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g2TestPools(t, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	rec := httptest.NewRecorder()
	srv.Handler("").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`eshu_api_db_pool_max_open_connections{otel_scope_name="eshu-api/otelsdk"`,
		`pool="` + authG2SessionPoolLabel + `"`,
		`pool="` + authG2AuditPoolLabel + `"`,
		authAuditEventsMetric + `{otel_scope_name="eshu-api/otelsdk"`,
		`result="ok"`,
		`result="error"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /metrics lacks %q", want)
		}
	}
	assertNoSecrets(t, "metrics", body)
}

// TestAuthG2BootFlagOffMountsNothing pins the dark default with pools
// present: nothing is read or mounted and the d8 lane answers.
func TestAuthG2BootFlagOffMountsNothing(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, map[string]string{}, g2TestPools(t, true, true))
	if err != nil || lib != nil || logs != "" {
		t.Fatalf("flag off = (%v, %v, %q), want nothing", lib, err, logs)
	}
	if rec := g2Get(srv, "/api/v0/auth/profile", "key"); rec.Code != http.StatusTeapot {
		t.Fatalf("flag-off GET profile = %d, want the core write-through 418", rec.Code)
	}
}

// TestBootWiresAuthG2ThroughBuild pins that build() hands the opened
// pools to the flag-ON step: both DSNs in the environment mount the
// library, and the closers list the OTEL providers before the pools.
func TestBootWiresAuthG2ThroughBuild(t *testing.T) {
	stubAuthPoolOpen(t)
	restoreOtelGlobal(t)
	bootFlag(t, true)
	t.Setenv(localAuthEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(oidcBearerAudienceEnv, "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	if b.libraryAuth == nil || b.libraryAuth.g2 == nil {
		t.Fatal("build() did not mount the G2 library with both DSNs set")
	}
	names := []string{}
	for _, c := range b.closers() {
		names = append(names, c.name)
	}
	if strings.Join(names, ",") != otelProvidersCloser+",auth_library_pools" {
		t.Fatalf("closers = %v, want OTEL providers then the auth library pools", names)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/browser-session", nil)
	req.Header.Set("Authorization", "Bearer key")
	b.handler.ServeHTTP(rec, req)
	if !libraryAnswered(rec) {
		t.Fatalf("GET browser-session through build() = %d %q, want the library 401", rec.Code, rec.Body.String())
	}
}
