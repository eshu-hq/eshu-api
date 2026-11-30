// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Auth-G7b L1 boot (eshu-hq/eshu-api#609): with the compute flag on, the
// G2 chain built, and the oauth_login pool configured, the boot would
// build a coreserve NewCoreServeMux over the oauth_login pool and hand it
// to the G7 seam. At coreserve v0.3.0 the guarded login-path egress client
// seam does not exist (oidclogin/connector.go discovers over
// http.DefaultClient, githublogin/connector.go dials its own client, and
// core Deps carries no HTTP client), so the mountable form is blocked and
// the boot stays fail-closed: any live IdP configuration fails the boot
// fast, anything else leaves G7b unmounted with one WARN, and the four
// routes answer the G1 local 503 (flag on) or their legacy lane (flag
// off).

// g7bOAuthTestDSN is a dead-port DSN on its own login: the pool opens
// lazily, so the boot never dials it.
const g7bOAuthTestDSN = "postgres://g7bou7k:g7boupw7k@127.0.0.1:1/g2db?sslmode=disable"

// g7bSecretFragments must never appear in a log line or boot error.
var g7bSecretFragments = []string{"g7boupw7k", "g7bou7k"}

// g7bTestPools opens lazy pools for the selected entries.
func g7bTestPools(t *testing.T, session, audit, oauth bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if oauth {
		vars[authwrite.OAuthLoginDSNEnv] = g7bOAuthTestDSN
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

// g7bWarnLines returns the auth-G7b unmounted WARN lines of a JSON log.
func g7bWarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG7bUnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

// g7bRequest serves one G7b route with an empty body through the full
// chain.
func g7bRequest(h http.Handler, route string, cred func(*http.Request)) *httptest.ResponseRecorder {
	method, path, _ := strings.Cut(route, " ")
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Correlation-ID", "corr-boot")
	cred(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertNoG7bSecrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoSecrets(t, what, text)
	for _, frag := range g7bSecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG7bBootMountsNothingWithoutFullPreconditions pins the fail-closed
// states: no G7b mux in any of them, the G1 local 503 on every G7b route,
// never the relay, and exactly one auth-G7b WARN at boot (none per request)
// naming every absent variable, never a value. The G2 lane is unaffected.
func TestAuthG7bBootMountsNothingWithoutFullPreconditions(t *testing.T) {
	cases := []struct {
		name                  string
		key                   string
		session, audit, oauth bool
		wantG2                bool
		absent, present       []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.OAuthLoginDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.OAuthLoginDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "oauth only", key: "key", oauth: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.OAuthLoginDSNEnv, apiKeyEnvVar},
		},
		{
			name: "oauth and session", key: "key", session: true, oauth: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.OAuthLoginDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, oauth: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.OAuthLoginDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
		{
			name: "all pools, no IdP env", key: "key", session: true, audit: true, oauth: true, wantG2: true,
			absent: []string{authG7bGuardRequirement}, present: []string{authwrite.OAuthLoginDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.oauth {
				pools = g7bTestPools(t, tc.session, tc.audit, tc.oauth)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g7b != nil {
				t.Fatal("G7b mux built without the guarded login egress client")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g7b_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g7b_mounted=false", logs.String())
			}
			cookie := func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g7b-boot-cookie"})
			}
			for _, route := range api.AuthG7bRoutes() {
				for i, cred := range []func(*http.Request){bearer("key"), cookie, func(*http.Request) {}} {
					rec := g7bRequest(srv.Handler(""), route, cred)
					if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
						t.Errorf("%s [credential %d] = %d %q, want the G1 local 503", route, i, rec.Code, rec.Body.String())
					}
				}
			}
			warns := g7bWarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G7b WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, api.AuthG7bRoutes()...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG7bSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG7bBootFailsFastWhenIdPConfiguredLive pins the fail-fast gate:
// flag on with the oauth_login pool, the G2 chain, and either IdP family
// configured as live refuses the boot (never a DSN or secret value in the
// error), instead of leaving G7b silently unmounted while the operator
// believes login is live. The refusal has two layers: an *_ENABLED family
// is refused by core's own nil-DB probe build (names the flag and the login
// family), while a config-file-only family passes the probe and is refused
// by the G7b gate (names the flag, the guard requirement, and the live IdP
// variables).
func TestAuthG7bBootFailsFastWhenIdPConfiguredLive(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]string
		want  []string
	}{
		{"oidc enabled", map[string]string{"ESHU_AUTH_OIDC_ENABLED": "1"}, []string{"oidc login"}},
		{"oidc enabled true", map[string]string{"ESHU_AUTH_OIDC_ENABLED": "true"}, []string{"oidc login"}},
		{"oidc config file", map[string]string{"ESHU_AUTH_OIDC_CONFIG_FILE": "/etc/eshu/oidc.json"}, []string{"oidc login"}},
		{"github enabled", map[string]string{"ESHU_AUTH_GITHUB_ENABLED": "1"}, []string{"github login"}},
		{"github config file", map[string]string{"ESHU_AUTH_GITHUB_CONFIG_FILE": "/etc/eshu/github.json"}, []string{"github login"}},
		{"both families", map[string]string{"ESHU_AUTH_OIDC_ENABLED": "1", "ESHU_AUTH_GITHUB_ENABLED": "true"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			pools := g7bTestPools(t, true, true, true)
			_, lib, logs, err := g2ApplyKey(t, core.URL, "key", g2BootEnv(t, tc.extra), pools)
			if err == nil {
				t.Fatal("applyAuthComputeWith() = nil, want the fail-fast refusal")
			}
			msg := err.Error()
			if !strings.Contains(msg, api.AuthComputeEnvVar) {
				t.Errorf("boot error %q lacks the flag", msg)
			}
			for _, want := range tc.want {
				if !strings.Contains(msg, want) {
					t.Errorf("boot error %q lacks %q", msg, want)
				}
			}
			assertNoG7bSecrets(t, "error", msg)
			assertNoG7bSecrets(t, "log", logs.String())
			if lib != nil && lib.g7b != nil {
				t.Fatal("G7b mux built on the fail-fast path")
			}
		})
	}
}

// TestAuthG7bGateRefusesLiveIdPWithoutPools pins the fail-fast ordering:
// a live IdP refuses the build even when the oauth_login pool or the G2
// chain is absent, so a live-looking operator config can never boot
// silently unmounted (reviewd P2 on PR #624: the live check used to run
// after the pools/chain early return).
func TestAuthG7bGateRefusesLiveIdPWithoutPools(t *testing.T) {
	cases := []struct {
		name                  string
		session, audit, oauth bool
		chain                 bool
	}{
		{"config file, oauth pool missing", true, true, false, true},
		{"config file, session pool missing", false, true, true, true},
		{"config file, chain missing", true, true, true, false},
		{"config file, everything missing", false, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{"ESHU_AUTH_OIDC_CONFIG_FILE": "/etc/eshu/oidc.json"}
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.oauth {
				pools = g7bTestPools(t, tc.session, tc.audit, tc.oauth)
			}
			in := authLibraryInputs{
				getenv: bootEnv(g2BootEnv(t, extra)),
				apiKey: "key",
				pools:  pools,
				log:    testG7bLogger(),
			}
			lib := &libraryAuth{}
			if tc.chain {
				lib.chain = &authLibraryChain{}
			}
			if err := buildAuthG7b(lib, in); err == nil {
				t.Fatal("buildAuthG7b() = nil, want the guard refusal for a live IdP")
			} else {
				msg := err.Error()
				for _, want := range []string{api.AuthComputeEnvVar, authG7bGuardRequirement, "ESHU_AUTH_OIDC_CONFIG_FILE"} {
					if !strings.Contains(msg, want) {
						t.Errorf("gate error %q lacks %q", msg, want)
					}
				}
				assertNoG7bSecrets(t, "error", msg)
			}
			if lib.g7b != nil {
				t.Fatal("G7b mux built on the gate refusal path")
			}
		})
	}
}

// TestAuthG7bBootIdPDisabledValuesAreNotLive pins the liveness boundary:
// explicit false-y enablement values and empty config paths do not count
// as a live IdP, so the boot stays on the unmounted WARN path and does not
// fail.
func TestAuthG7bBootIdPDisabledValuesAreNotLive(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	pools := g7bTestPools(t, true, true, true)
	extra := map[string]string{
		"ESHU_AUTH_OIDC_ENABLED": "false", "ESHU_AUTH_OIDC_CONFIG_FILE": "",
		"ESHU_AUTH_GITHUB_ENABLED": "0", "ESHU_AUTH_GITHUB_CONFIG_FILE": "   ",
	}
	_, lib, logs, err := g2ApplyKey(t, core.URL, "key", g2BootEnv(t, extra), pools)
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v, want the unmounted boot", err)
	}
	if lib.g7b != nil {
		t.Fatal("G7b mux built without the guarded login egress client")
	}
	if warns := g7bWarnLines(logs.String()); len(warns) != 1 {
		t.Fatalf("auth-G7b WARN lines = %d, want exactly one:\n%s", len(warns), logs.String())
	}
}

// TestAuthG7bBootLogAttrs pins the wiring info line key: the line always
// carries auth_g7b_mounted (false until the mountable form lands), so the
// operator-facing key cannot drift from the holder.
func TestAuthG7bBootLogAttrs(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	_, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g7bTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib.g7b != nil {
		t.Fatal("G7b mux built without the guarded login egress client")
	}
	if !strings.Contains(logs, `"auth_g7b_mounted":false`) {
		t.Errorf("boot log %q lacks auth_g7b_mounted=false", logs)
	}
	if !strings.Contains(logs, "library auth wiring built") {
		t.Errorf("boot log %q lacks the wiring info line", logs)
	}
}

// testG7bLogger returns a discard logger for direct buildAuthG7b calls.
func testG7bLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))
}

// TestAuthG7bGateRefusesLiveIdP pins the G7b guard gate itself: with the
// oauth_login pool and a G2 chain present, any live IdP variable refuses
// the build with an error naming the flag, the guard requirement, and the
// live variables (never a value). Through the full boot core's nil-DB
// probe build fires first; this gate is the second layer, so a future core
// that tolerates IdP config on a nil DB still cannot mount G7b unguarded.
func TestAuthG7bGateRefusesLiveIdP(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]string
		want  []string
	}{
		{"oidc enabled", map[string]string{"ESHU_AUTH_OIDC_ENABLED": "1"}, []string{"ESHU_AUTH_OIDC_ENABLED"}},
		{"oidc config file", map[string]string{"ESHU_AUTH_OIDC_CONFIG_FILE": "/etc/eshu/oidc.json"}, []string{"ESHU_AUTH_OIDC_CONFIG_FILE"}},
		{"github enabled", map[string]string{"ESHU_AUTH_GITHUB_ENABLED": "true"}, []string{"ESHU_AUTH_GITHUB_ENABLED"}},
		{"github config file", map[string]string{"ESHU_AUTH_GITHUB_CONFIG_FILE": "/etc/eshu/github.json"}, []string{"ESHU_AUTH_GITHUB_CONFIG_FILE"}},
		{
			"both families",
			map[string]string{"ESHU_AUTH_OIDC_ENABLED": "1", "ESHU_AUTH_GITHUB_ENABLED": "1"},
			[]string{"ESHU_AUTH_OIDC_ENABLED", "ESHU_AUTH_GITHUB_ENABLED"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pools := g7bTestPools(t, true, true, true)
			in := authLibraryInputs{
				getenv: bootEnv(g2BootEnv(t, tc.extra)),
				apiKey: "key",
				pools:  pools,
				log:    testG7bLogger(),
			}
			lib := &libraryAuth{chain: &authLibraryChain{}}
			if err := buildAuthG7b(lib, in); err == nil {
				t.Fatal("buildAuthG7b() = nil, want the guard refusal")
			} else {
				msg := err.Error()
				for _, want := range append([]string{api.AuthComputeEnvVar, authG7bGuardRequirement}, tc.want...) {
					if !strings.Contains(msg, want) {
						t.Errorf("gate error %q lacks %q", msg, want)
					}
				}
				assertNoG7bSecrets(t, "error", msg)
			}
			if lib.g7b != nil {
				t.Fatal("G7b mux built on the gate refusal path")
			}
		})
	}
}
