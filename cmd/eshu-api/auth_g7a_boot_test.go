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

// Auth-G7a L1 boot (eshu-hq/eshu-api#606): with the compute flag on, the
// G2 chain built, and the saml_login pool configured, the boot builds a
// coreserve NewCoreServeMux whose handlers run over the saml_login pool and
// hands it to the G7 seam. Any other state mounts nothing, so the three
// G7a routes answer their legacy lane (flag off) or the G1 local 503 (flag
// on). SAML itself is env-gated in the wiring: with ESHU_SAML_PROVIDERS_JSON
// unset the mounted routes answer the library's own 503.

// g7aSAMLLoginTestDSN is a dead-port DSN on its own login: the pool opens
// lazily, so the boot never dials it.
const g7aSAMLLoginTestDSN = "postgres://g7asl7k:g7aslpw7k@127.0.0.1:1/g2db?sslmode=disable"

// g7aSecretFragments must never appear in a log line or boot error.
var g7aSecretFragments = []string{"g7aslpw7k", "g7asl7k"}

// g7aBootSAMLEnv is a well-formed one-provider SAML environment. The
// metadata is opaque here: the wiring only checks it is non-empty.
func g7aBootSAMLEnv() map[string]string {
	return map[string]string{
		authSAMLProvidersEnv: `[{"provider_config_id":"pc-g7a-boot","service_provider_entity_id":"https://eshu.g7a.invalid/sp",` +
			`"service_provider_acs_url":"https://eshu.g7a.invalid/acs","identity_provider_metadata_xml_env":"G7A_BOOT_IDP_METADATA"}]`,
		"G7A_BOOT_IDP_METADATA": "<md:EntityDescriptor/>",
	}
}

// g7aTestPools opens lazy pools for the selected entries.
func g7aTestPools(t *testing.T, session, audit, samlLogin bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if samlLogin {
		vars[authwrite.SAMLLoginDSNEnv] = g7aSAMLLoginTestDSN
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

// g7aWarnLines returns the auth-G7a unmounted WARN lines of a JSON log.
func g7aWarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG7aUnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

// g7aRequest serves one G7a route (wildcard filled) through the full
// chain; the ACS gets an empty form.
func g7aRequest(h http.Handler, route string, cred func(*http.Request)) *httptest.ResponseRecorder {
	method, path, _ := strings.Cut(route, " ")
	path = strings.ReplaceAll(path, "{provider_id}", "pc-g7a-boot")
	req := httptest.NewRequest(method, path, strings.NewReader(""))
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("X-Correlation-ID", "corr-boot")
	cred(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// g7aLibraryUnconfigured reports whether rec is the library's own SAML 503
// (ESHU_SAML_PROVIDERS_JSON unset): never the G1 local 503.
func g7aLibraryUnconfigured(rec *httptest.ResponseRecorder) bool {
	body := rec.Body.String()
	return rec.Code == http.StatusServiceUnavailable && !strings.Contains(body, "auth compute store is not configured") &&
		(strings.Contains(body, "saml provider store is not configured") || strings.Contains(body, "saml login is not configured"))
}

func assertNoG7aSecrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoSecrets(t, what, text)
	for _, frag := range g7aSecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG7aBootMountsTheLibrary pins the mount: with the G2 pools and the
// saml_login pool set and no SAML environment, every G7a route answers
// every credential class with the library's own SAML 503 (the screaming
// core would fail the test), the boot logs no G7a WARN,
// auth_g7a_mounted=true and auth_g7a_saml_env=false, the wiring line names
// auth-G7a, and no other G6 or G7 class mux is built.
func TestAuthG7aBootMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g7aTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil || lib.g7a == nil {
		t.Fatal("boot did not mount both the G2 and the G7a library")
	}
	if lib.g6a != nil || lib.g6b != nil || lib.g6c != nil || lib.g6d != nil || lib.g7b != nil {
		t.Fatal("the G7a boot built another G6 or G7 class mux")
	}
	for _, want := range []string{`"auth_g7a_mounted":true`, `"auth_g7a_saml_env":false`, "auth-G7a routes are mounted"} {
		if !strings.Contains(logs, want) {
			t.Errorf("boot log %q lacks %s", logs, want)
		}
	}
	if warns := g7aWarnLines(logs); len(warns) != 0 {
		t.Errorf("auth-G7a WARN lines with the saml_login pool set: %v", warns)
	}
	cookie := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g7a-boot-cookie"})
	}
	for _, route := range api.AuthG7aRoutes() {
		for i, cred := range []func(*http.Request){func(*http.Request) {}, bearer("key"), cookie} {
			if rec := g7aRequest(srv.Handler(""), route, cred); !g7aLibraryUnconfigured(rec) {
				t.Errorf("%s [credential %d] = %d %q, want the library's SAML 503", route, i, rec.Code, rec.Body.String())
			}
		}
	}
	assertNoG7aSecrets(t, "log", logs)
}

// TestAuthG7aBootWithoutPoolMountsNothing pins the fail-closed states: no
// G7a mux, the G1 local 503 on every G7a route, never the relay, and
// exactly one auth-G7a WARN at boot (none per request) naming every absent
// variable, never a value. The G2 lane is unaffected.
func TestAuthG7aBootWithoutPoolMountsNothing(t *testing.T) {
	cases := []struct {
		name                      string
		key                       string
		session, audit, samlLogin bool
		wantG2                    bool
		absent, present           []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.SAMLLoginDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.SAMLLoginDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "saml_login only", key: "key", samlLogin: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.SAMLLoginDSNEnv, apiKeyEnvVar},
		},
		{
			name: "saml_login and session", key: "key", session: true, samlLogin: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.SAMLLoginDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, samlLogin: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.SAMLLoginDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.samlLogin {
				pools = g7aTestPools(t, tc.session, tc.audit, tc.samlLogin)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g7a != nil {
				t.Fatal("G7a mux built without its preconditions")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g7a_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g7a_mounted=false", logs.String())
			}
			cookie := func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g7a-boot-cookie"})
			}
			for _, route := range api.AuthG7aRoutes() {
				for i, cred := range []func(*http.Request){bearer("key"), cookie, func(*http.Request) {}} {
					rec := g7aRequest(srv.Handler(""), route, cred)
					if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
						t.Errorf("%s [credential %d] = %d %q, want the G1 local 503", route, i, rec.Code, rec.Body.String())
					}
				}
			}
			warns := g7aWarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G7a WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, api.AuthG7aRoutes()...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG7aSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG7aBootSAMLEnvGates pins how the SAML environment
// (ESHU_SAML_PROVIDERS_JSON, core core/auth/adapters_saml.go:71-73,
// 113-115) meets the boot:
//
//   - without the saml_login pool, any SAML environment still refuses the
//     flag-ON boot at the probe wiring, as before G7a: no mux could serve
//     SAML, so the env is a misconfiguration;
//   - with the saml_login pool and a well-formed environment, the boot
//     mounts G7a and logs auth_g7a_saml_env=true, and the routes reach the
//     library (here its store failure on the dead pool), never the G1 503;
//   - with the saml_login pool and a malformed environment, every wave's
//     wiring parses it, so the G2 wiring refuses the boot first and no wave
//     mounts: one bad SAML variable takes down every auth mux. The error
//     names the flag and never a value.
//   - with the saml_login pool, a set environment, and G7a otherwise
//     unmounted (a G2 DSN or the enforcement source absent), the boot
//     fails fast at buildAuthG7a instead of WARNing unmounted: the error
//     names the flag, the SAML variable, and every absent variable (never
//     a value), and no library holder comes back.
func TestAuthG7aBootSAMLEnvGates(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	if _, _, _, err := g2Apply(t, core.URL, g2BootEnv(t, g7aBootSAMLEnv()), g7aTestPools(t, true, true, false)); err == nil ||
		!strings.Contains(err.Error(), "postgres is required when SAML providers are configured") {
		t.Fatalf("SAML env without the saml_login pool: boot err = %v, want the probe refusal", err)
	}

	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, g7aBootSAMLEnv()), g7aTestPools(t, true, true, true))
	if err != nil || lib == nil || lib.g7a == nil {
		t.Fatalf("SAML env with the saml_login pool: boot = %v (G7a mounted %v), want a mount", err, lib != nil && lib.g7a != nil)
	}
	if !strings.Contains(logs, `"auth_g7a_saml_env":true`) {
		t.Errorf("boot log lacks auth_g7a_saml_env=true: %s", logs)
	}
	for _, route := range api.AuthG7aRoutes() {
		rec := g7aRequest(srv.Handler(""), route, func(*http.Request) {})
		if rec.Code == http.StatusServiceUnavailable || rec.Code == http.StatusBadGateway || rec.Code/100 == 2 {
			t.Errorf("%s with SAML configured on a dead pool = %d %q, want the library's own non-503 answer", route, rec.Code, rec.Body.String())
		}
	}

	for name, raw := range map[string]string{
		"unknown field": `[{"id":"saml-1"}]`,
		"not json":      `{`,
		"missing env":   `[{"provider_config_id":"p","service_provider_entity_id":"e","service_provider_acs_url":"a","identity_provider_metadata_xml_env":"G7A_UNSET_METADATA"}]`,
	} {
		_, lib, _, err := g2Apply(t, core.URL, g2BootEnv(t, map[string]string{authSAMLProvidersEnv: raw}), g7aTestPools(t, true, true, true))
		if err == nil || !strings.Contains(err.Error(), api.AuthComputeEnvVar) || !strings.Contains(err.Error(), "auth-G2 library wiring") ||
			!strings.Contains(err.Error(), "configure saml sso") {
			t.Errorf("malformed SAML env (%s): boot err = %v, want the auth-G2 wiring refusal naming the flag", name, err)
		}
		if lib != nil {
			t.Errorf("malformed SAML env (%s): the boot returned a library holder, want none", name)
		}
		if err != nil {
			assertNoG7aSecrets(t, "boot error", err.Error())
		}
	}

	// A set SAML environment with G7a otherwise unmounted must fail the
	// boot fast (eshu-hq/eshu-api#606 3b): a WARN+nil would leave the
	// operator believing SAML simply stayed dark, while the environment
	// promises it. The error names the flag and every absent variable
	// (never a value), and no library holder comes back.
	for _, tc := range []struct {
		name                      string
		session, audit, samlLogin bool
		key                       string
		absent, present           []string
	}{
		{
			name: "saml_login only", session: false, audit: false, samlLogin: true, key: "key",
			absent:  []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
			present: []string{authwrite.SAMLLoginDSNEnv, apiKeyEnvVar},
		},
		{
			name: "saml_login and session", session: true, audit: false, samlLogin: true, key: "key",
			absent:  []string{authwrite.AuditDSNEnv},
			present: []string{authwrite.SAMLLoginDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, samlLogin: true, key: "",
			absent:  []string{apiKeyEnvVar},
			present: []string{authwrite.SAMLLoginDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, g7aBootSAMLEnv()),
				g7aTestPools(t, tc.session, tc.audit, tc.samlLogin))
			if err == nil {
				t.Fatalf("SAML env with G7a unmounted (%s): boot err = nil, want the fail-fast refusal", tc.name)
			}
			if lib != nil {
				t.Errorf("SAML env with G7a unmounted (%s): the boot returned a library holder, want none", tc.name)
			}
			for _, want := range append([]string{api.AuthComputeEnvVar, authSAMLProvidersEnv}, tc.absent...) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("SAML env with G7a unmounted (%s): boot err %q lacks %q", tc.name, err.Error(), want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(err.Error(), name) {
					t.Errorf("SAML env with G7a unmounted (%s): boot err %q names %s, which is set", tc.name, err.Error(), name)
				}
			}
			assertNoG7aSecrets(t, "boot error", err.Error())
			assertNoG7aSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG7aBootRegistersPoolStats pins the saml_login pool gauges and its
// connect-failure rows on GET /metrics beside the G2 pools (three pools x
// nine reasons, all zero), and that the G7a wiring audit decorator shares
// the one audit counter (two rows, not four).
func TestAuthG7aBootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g7aTestPools(t, true, true, true))
	if err != nil || lib.g7a == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G7a mounted %v)", err, lib != nil && lib.g7a != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	if !strings.Contains(body, `pool="`+authG7aSAMLLoginPoolLabel+`"`) {
		t.Errorf("GET /metrics lacks the %s pool", authG7aSAMLLoginPoolLabel)
	}
	reasons := authwrite.ConnectReasons()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), 3*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d", otelsdk.ConnectFailuresMetric, got, want)
	}
	for _, r := range reasons {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG7aSAMLLoginPoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("saml_login %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G7a audit decorator shares the G2 counter", authAuditEventsMetric, n)
	}
	assertNoG7aSecrets(t, "metrics", body)
}

// TestAuthG7aAuditAppendSurvivesExpiredRequest pins the G7a wiring's
// GovernanceAudit (G6/G7 ruling section 7): it is the G4 decorator over
// the AUDIT pool (never the saml_login pool), sharing the chain's counter,
// and an append handed an already expired request context still runs on a
// live context bounded by core's 500ms and is counted. The ACS appends one
// login row on every outcome through it; metadata and login append none.
func TestAuthG7aAuditAppendSurvivesExpiredRequest(t *testing.T) {
	_, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g7aTestPools(t, true, true, true))
	if err != nil || lib.chain == nil {
		t.Fatalf("applyAuthComputeWith() = %v (chain %v)", err, lib != nil && lib.chain != nil)
	}
	pools := g7aTestPools(t, true, true, true)
	store, err := authG7aAuditStore(lib, authLibraryInputs{pools: pools, log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("authG7aAuditStore: %v", err)
	}
	shared := lib.chain.audit.(*countingAuditAppender)
	if store.counted.counter != shared.counter {
		t.Fatal("the G7a audit decorator does not share the chain's audit counter")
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
	if _, err := authG7aAuditStore(lib, authLibraryInputs{pools: g7aTestPools(t, true, false, true), log: slog.New(slog.DiscardHandler)}); err == nil {
		t.Fatal("authG7aAuditStore without the audit pool = nil error, want a refusal")
	}
}

// TestAuthG7aUnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to
// the seam's own route list (api.AuthG7aRoutes): every route appears once,
// and the WARN names no other /api/ route (not the OIDC or GitHub pairs).
func TestAuthG7aUnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	warnAuthG7aUnmounted(slog.New(slog.NewTextHandler(&buf, nil)), []string{authwrite.SAMLLoginDSNEnv})
	text := buf.String()
	routes := api.AuthG7aRoutes()
	if len(routes) != 3 {
		t.Fatalf("seam routes = %d, want the three G7a routes", len(routes))
	}
	for _, route := range routes {
		if got := strings.Count(text, route+","); got+strings.Count(text, route+" answer") != 1 {
			t.Errorf("WARN names %q %d times, want once", route, got)
		}
	}
	if listed := strings.Count(text, " /api/"); listed != len(routes) {
		t.Errorf("WARN lists %d /api/ entries, want %d", listed, len(routes))
	}
	for _, other := range []string{"/oidc/", "/github/"} {
		if strings.Contains(text, other) {
			t.Errorf("WARN names %s, a G7b route", other)
		}
	}
}

// TestBootWiresAuthG7aThroughBuild pins that build() mounts the G7a library
// when the G2 DSNs and the saml_login DSN are in the environment.
func TestBootWiresAuthG7aThroughBuild(t *testing.T) {
	stubAuthPoolOpen(t)
	restoreOtelGlobal(t)
	bootFlag(t, true)
	t.Setenv(localAuthEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(authwrite.SAMLLoginDSNEnv, g7aSAMLLoginTestDSN)
	t.Setenv(authSAMLProvidersEnv, "")
	t.Setenv(oidcBearerAudienceEnv, "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	if b.libraryAuth == nil || b.libraryAuth.g7a == nil {
		t.Fatal("build() did not mount the G7a library with the G2 and saml_login DSNs set")
	}
	if rec := g7aRequest(b.handler, "POST /api/v0/auth/saml/providers/{provider_id}/acs", func(*http.Request) {}); !g7aLibraryUnconfigured(rec) {
		t.Fatalf("POST acs through build() = %d %q, want the library's SAML 503", rec.Code, rec.Body.String())
	}
}
