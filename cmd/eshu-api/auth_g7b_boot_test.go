// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Auth-G7b L1 boot (eshu-hq/eshu-api#609): with the compute flag on, the
// G2 chain built, and the oauth_login pool configured, the boot builds a
// coreserve NewCoreServeMux over the oauth_login pool and hands it to the
// G7 seam (auth_g7b_boot_flip_test.go pins the mount matrix). The guarded
// login-path egress client (internal/idpegress.NewLoginClient into the
// pinned LoginHTTPClient seam, go/coreserve v0.6.0) is a mount
// precondition like the pools. This file pins the unmounted states: a
// live IdP configuration with any precondition absent fails the boot
// fast, anything else absent leaves G7b unmounted with one WARN, and the
// four routes answer the G1 local 503 (flag on) or their legacy lane
// (flag off).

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
				t.Fatal("G7b mux built without its preconditions")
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

// TestAuthG7bBootRefusesUnusableIdPConfigFile pins the remaining
// fail-fast layer for full preconditions: a live config file the wave
// wirings cannot read refuses the boot (never a DSN or secret value in
// the error). Live configurations the library accepts mount instead
// (auth_g7b_boot_flip_test.go), and a live configuration with a mount
// precondition absent refuses at the probe or the G7b gate
// (TestAuthG7bBootFailsFastWhenLiveIdPAndPreconditionAbsent).
func TestAuthG7bBootRefusesUnusableIdPConfigFile(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]string
		want  []string
	}{
		{"oidc config file", map[string]string{"ESHU_AUTH_OIDC_CONFIG_FILE": "/etc/eshu/oidc.json"}, []string{"oidc login"}},
		{"github config file", map[string]string{"ESHU_AUTH_GITHUB_CONFIG_FILE": "/etc/eshu/github.json"}, []string{"github login"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			pools := g7bTestPools(t, true, true, true)
			_, lib, logs, err := g2ApplyKey(t, core.URL, "key", g2BootEnv(t, tc.extra), pools)
			if err == nil {
				t.Fatal("applyAuthComputeWith() = nil, want the config refusal")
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
				t.Fatal("G7b mux built on the config refusal path")
			}
		})
	}
}

// TestAuthG7bGateRefusesLiveIdPWithoutPools pins the fail-fast ordering:
// a live IdP refuses the build even when the oauth_login pool or the G2
// chain is absent, so a live-looking operator config can never boot
// silently unmounted (reviewd P2 on PR #624). Through the full boot the
// DB-nil probe or an earlier wave may refuse first; this gate is the
// G7b-owned layer.
func TestAuthG7bGateRefusesLiveIdPWithoutPools(t *testing.T) {
	cases := []struct {
		name                  string
		session, audit, oauth bool
		chain                 bool
	}{
		{"config file, oauth pool missing", true, true, false, true},
		{"config file, session pool missing (no chain)", false, true, true, false},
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
				t.Fatal("buildAuthG7b() = nil, want the fail-fast refusal for a live IdP")
			} else {
				msg := err.Error()
				for _, want := range []string{api.AuthComputeEnvVar, "ESHU_AUTH_OIDC_CONFIG_FILE", "auth-G7b is not mounted"} {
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
// as a live IdP. With full preconditions the mux mounts regardless (the
// library's own login handlers stay unconfigured), and nothing fails or
// WARNs.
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
		t.Fatalf("applyAuthComputeWith() = %v, want the mounted boot", err)
	}
	if lib.g7b == nil {
		t.Fatal("G7b mux not built with full preconditions")
	}
	if warns := g7bWarnLines(logs.String()); len(warns) != 0 {
		t.Fatalf("auth-G7b WARN lines = %d, want none on the mounted boot:\n%s", len(warns), logs.String())
	}
}

// TestAuthG7bBootLogAttrs pins the wiring info line keys: the line always
// carries auth_g7b_mounted and auth_g7b_egress_guard (strict on the
// mounted boot), so the operator-facing keys cannot drift from the
// holder.
func TestAuthG7bBootLogAttrs(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	_, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g7bTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib.g7b == nil {
		t.Fatal("G7b mux not built with full preconditions")
	}
	if !strings.Contains(logs, `"auth_g7b_mounted":true`) {
		t.Errorf("boot log %q lacks auth_g7b_mounted=true", logs)
	}
	if !strings.Contains(logs, `"auth_g7b_egress_guard":"strict"`) {
		t.Errorf("boot log %q lacks auth_g7b_egress_guard=strict", logs)
	}
	if !strings.Contains(logs, "library auth wiring built") {
		t.Errorf("boot log %q lacks the wiring info line", logs)
	}
}

// testG7bLogger returns a discard logger for direct buildAuthG7b calls.
func testG7bLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))
}

// TestAuthG7bGateRefusesLiveIdPWithBrokenGuard pins the G7b gate itself:
// with the oauth_login pool and a G2 chain present but the login client
// refused (nil or error), any live IdP variable refuses the build with an
// error naming the flag, the guard, and the live variables (never a
// value). A live IdP with a working guard proceeds past this gate to the
// audit store and mux build; the full-boot matrix is in
// auth_g7b_boot_flip_test.go.
func TestAuthG7bGateRefusesLiveIdPWithBrokenGuard(t *testing.T) {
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
		for _, broken := range []struct {
			name string
			err  error
		}{{"client nil", nil}, {"client error", errors.New("guard build refused")}} {
			t.Run(tc.name+"/"+broken.name, func(t *testing.T) {
				overrideG7bLoginClient(t, nil, broken.err)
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
					for _, want := range append([]string{api.AuthComputeEnvVar, authG7bGuardAbsent}, tc.want...) {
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
}
