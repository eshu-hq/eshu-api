// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Auth-G7b mountable flip (eshu-hq/eshu-api#609): with the compute flag
// on, the G2 chain built, the oauth_login pool configured, and the
// guarded login egress client built (internal/idpegress.NewLoginClient
// into the pinned LoginHTTPClient seam, go/coreserve v0.6.0), the boot
// builds a coreserve NewCoreServeMux over the oauth_login pool and hands
// it to the G7 seam, regardless of IdP environment. A live IdP
// configuration with any precondition absent refuses the boot; anything
// else absent leaves G7b unmounted with one WARN and the G1 local 503.

// g7bOIDCConfigFile writes a one-provider OIDC config file for the live
// boot legs and returns its path. The issuer is never fetched at boot.
func g7bOIDCConfigFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "oidc.json")
	conf := `{"version":1,"providers":[{"provider_config_id":"pc-g7b-boot","issuer_url":"https://idp.example.invalid","client_id":"eshu-boot","redirect_url":"https://eshu.example.invalid/api/v0/auth/oidc/callback","tenant_id":"t-active","workspace_id":"w-1"}]}`
	if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
		t.Fatalf("write OIDC config: %v", err)
	}
	return path
}

// TestAuthG7bBootMountsTheLibrary pins the mount: with the G2 pools and
// the oauth_login pool set and no IdP environment, the G7b mux mounts
// with the strict guard, the boot logs no G7b WARN and
// auth_g7b_mounted=true with auth_g7b_egress_guard=strict, the wiring
// line names auth-G7b, no other G6/G7 class mux is built, and every G7b
// route is answered by the library, never the G1 local 503 or the relay.
func TestAuthG7bBootMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g7bTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil || lib.g7b == nil {
		t.Fatal("boot did not mount both the G2 and the G7b library")
	}
	if lib.g6a != nil || lib.g6b != nil || lib.g6c != nil || lib.g6d != nil || lib.g7a != nil {
		t.Fatal("the G7b boot built another G6 or G7 class mux")
	}
	for _, want := range []string{`"auth_g7b_mounted":true`, `"auth_g7b_egress_guard":"strict"`, "auth-G7b routes are mounted"} {
		if !strings.Contains(logs, want) {
			t.Errorf("boot log %q lacks %s", logs, want)
		}
	}
	if warns := g7bWarnLines(logs); len(warns) != 0 {
		t.Errorf("auth-G7b WARN lines with full preconditions: %v", warns)
	}
	for _, route := range api.AuthG7bRoutes() {
		rec := g7bRequest(srv.Handler(""), route, func(*http.Request) {})
		if strings.Contains(rec.Body.String(), "auth compute store is not configured") {
			t.Errorf("%s = %d %q, want the mounted library, not the G1 local 503", route, rec.Code, rec.Body.String())
		}
	}
	assertNoG7bSecrets(t, "log", logs)
}

// TestAuthG7bBootMountsWithLiveIdP pins the live mount: a live OIDC
// config with full preconditions mounts (the probe hides the activation
// variables, the wave wirings parse them), where the pre-flip boot
// refused. No fetch happens at boot: the issuer host does not resolve.
func TestAuthG7bBootMountsWithLiveIdP(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	extra := map[string]string{"ESHU_AUTH_OIDC_CONFIG_FILE": g7bOIDCConfigFile(t)}
	_, lib, logs, err := g2ApplyKey(t, core.URL, "key", g2BootEnv(t, extra), g7bTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v, want the live mount", err)
	}
	if lib == nil || lib.g7b == nil {
		t.Fatal("live IdP with full preconditions did not mount G7b")
	}
	if !strings.Contains(logs.String(), `"auth_g7b_mounted":true`) {
		t.Errorf("boot log lacks auth_g7b_mounted=true:\n%s", logs.String())
	}
	assertNoG7bSecrets(t, "log", logs.String())
}

// overrideG7bLoginClient swaps the G7b login-client constructor for one
// test and restores it after.
func overrideG7bLoginClient(t *testing.T, client *http.Client, err error) {
	t.Helper()
	prev := authG7bNewLoginClient
	authG7bNewLoginClient = func() (*http.Client, error) { return client, err }
	t.Cleanup(func() { authG7bNewLoginClient = prev })
}

// TestAuthG7bBootFailsFastWhenLiveIdPAndPreconditionAbsent pins the
// fail-fast matrix: a live IdP configuration with any mount precondition
// absent refuses the whole boot, naming the flag and the live variables
// and every absent variable, never a value. The client legs are the
// deliberate divergence from the G6d mirror: a live operator promise of
// login with a broken guard is a boot error, never WARN+503.
func TestAuthG7bBootFailsFastWhenLiveIdPAndPreconditionAbsent(t *testing.T) {
	live := func(t *testing.T) map[string]string {
		t.Helper()
		return map[string]string{"ESHU_AUTH_OIDC_CONFIG_FILE": g7bOIDCConfigFile(t), "ESHU_AUTH_GITHUB_ENABLED": "true"}
	}
	for _, tc := range []struct {
		name                  string
		key                   string
		session, audit, oauth bool
		client                *http.Client
		clientErr             error
		override              bool
		wantAbsent            []string
	}{
		// Without the pool the DB-nil probe sees the live variables and
		// refuses first (its refusal stands, as for G7a): the error names
		// the flag and the login family, not the G7b absent list.
		{
			name: "no oauth pool", key: "key", session: true, audit: true,
			wantAbsent: []string{"login"},
		},
		{
			name: "no chain (empty key)", session: true, audit: true, oauth: true,
			wantAbsent: []string{apiKeyEnvVar},
		},
		{
			name: "client nil", key: "key", session: true, audit: true, oauth: true,
			override: true, wantAbsent: []string{authG7bGuardAbsent},
		},
		{
			name: "client error", key: "key", session: true, audit: true, oauth: true,
			override: true, clientErr: errors.New("guard build refused"), wantAbsent: []string{authG7bGuardAbsent},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.override {
				overrideG7bLoginClient(t, tc.client, tc.clientErr)
			}
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.oauth {
				pools = g7bTestPools(t, tc.session, tc.audit, tc.oauth)
			}
			_, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, live(t)), pools)
			if err == nil {
				t.Fatal("applyAuthComputeWith() = nil, want the fail-fast refusal")
			}
			msg := err.Error()
			if !strings.Contains(msg, api.AuthComputeEnvVar) {
				t.Errorf("boot error %q lacks the flag", msg)
			}
			for _, want := range tc.wantAbsent {
				if !strings.Contains(msg, want) {
					t.Errorf("boot error %q lacks %q", msg, want)
				}
			}
			if strings.Contains(msg, "oidc.json") || strings.Contains(msg, "/") && strings.Contains(msg, "ESHU_AUTH_OIDC_CONFIG_FILE=") {
				t.Errorf("boot error %q carries a variable value", msg)
			}
			assertNoG7bSecrets(t, "error", msg)
			assertNoG7bSecrets(t, "log", logs.String())
			if lib != nil && lib.g7b != nil {
				t.Fatal("G7b mux built on the fail-fast path")
			}
		})
	}
}

// TestAuthG7bBootRefusesWithoutGuardWhenNotLive pins the not-live guard
// legs: when the login client constructor returns nil or fails and no
// IdP is live, the G7b mux is not built, the four routes answer the G1
// local 503, and the boot logs exactly one WARN naming the guard, with
// auth_g7b_mounted=false and the egress guard unmounted for that reason.
func TestAuthG7bBootRefusesWithoutGuardWhenNotLive(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client *http.Client
		err    error
	}{
		{name: "nil", client: nil, err: nil},
		{name: "failed", client: nil, err: errors.New("guard build refused")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			overrideG7bLoginClient(t, tc.client, tc.err)
			core := screamingCore(t)
			defer core.Close()
			srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g7bTestPools(t, true, true, true))
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g7b != nil {
				t.Fatal("G7b mux built without a login client")
			}
			if lib.g2 == nil {
				t.Fatal("the G2 lane did not mount beside the refused G7b")
			}
			if !strings.Contains(logs, `"auth_g7b_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g7b_mounted=false", logs)
			}
			if !strings.Contains(logs, `"auth_g7b_egress_guard":"unmounted:`+authG7bGuardAbsent+`"`) {
				t.Errorf("boot log %q lacks the unmounted guard reason", logs)
			}
			for _, route := range api.AuthG7bRoutes() {
				rec := g7bRequest(srv.Handler(""), route, func(*http.Request) {})
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
					t.Errorf("%s = %d %q, want the G1 local 503", route, rec.Code, rec.Body.String())
				}
			}
			warns := g7bWarnLines(logs)
			if len(warns) != 1 {
				t.Fatalf("auth-G7b WARN lines = %d, want exactly one at boot:\n%s", len(warns), logs)
			}
			if !strings.Contains(warns[0], authG7bGuardAbsent) {
				t.Errorf("unmounted WARN %q does not name the guard", warns[0])
			}
			assertNoG7bSecrets(t, "log", logs)
		})
	}
}

// TestAuthLibraryProbeGetenvHidesOAuthVars pins the DB-nil probe hide:
// with the oauth_login pool configured the probe does not see exactly the
// four OAuth activation variables, with the saml_login pool it does not
// see the SAML variable, the two hides compose independently, every
// other key passes through byte-identical, and with neither pool the
// probe sees the plain environment (its refusal stands).
func TestAuthLibraryProbeGetenvHidesOAuthVars(t *testing.T) {
	env := map[string]string{
		"ESHU_AUTH_OIDC_ENABLED": "true", "ESHU_AUTH_OIDC_CONFIG_FILE": "/etc/eshu/oidc.json",
		"ESHU_AUTH_GITHUB_ENABLED": "true", "ESHU_AUTH_GITHUB_CONFIG_FILE": "/etc/eshu/github.json",
		"ESHU_SAML_PROVIDERS_JSON": `[{"id":"s1"}]`, "ESHU_OTHER": "keep-me",
	}
	poolsWith := func(saml, oauth bool) *authwrite.Pools {
		vars := map[string]string{}
		if saml {
			vars[authwrite.SAMLLoginDSNEnv] = "postgres://saml7k:samlpw7k@127.0.0.1:1/g2db?sslmode=disable"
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
	oauthVars := append(append([]string{}, authG7bOIDCIdPEnv...), authG7bGitHubIdPEnv...)
	if len(oauthVars) != 4 {
		t.Fatalf("OAuth activation variables = %v, want exactly four", oauthVars)
	}
	for _, tc := range []struct {
		name        string
		saml, oauth bool
		hidden      []string
	}{
		{name: "neither pool"},
		{name: "oauth only", oauth: true, hidden: oauthVars},
		{name: "saml only", saml: true, hidden: []string{authSAMLProvidersEnv}},
		{name: "both pools", saml: true, oauth: true, hidden: append(append([]string{}, oauthVars...), authSAMLProvidersEnv)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			get := authLibraryProbeGetenv(bootEnv(env), poolsWith(tc.saml, tc.oauth))
			hidden := map[string]bool{}
			for _, k := range tc.hidden {
				hidden[k] = true
			}
			for key, want := range env {
				got := get(key)
				if hidden[key] {
					if got != "" {
						t.Errorf("probe getenv(%s) = %q, want hidden", key, got)
					}
				} else if got != want {
					t.Errorf("probe getenv(%s) = %q, want pass-through %q", key, got, want)
				}
			}
			if got := get("ESHU_MISSING"); got != "" {
				t.Errorf("probe getenv(ESHU_MISSING) = %q, want empty", got)
			}
		})
	}
}

// TestAuthG7bBootRegistersPoolStats pins the oauth_login pool gauges and
// its connect-failure rows on GET /metrics beside the G2 pools (three
// pools x nine reasons, all zero), and that the G7b wiring audit
// decorator shares the one audit counter (two rows, not four).
func TestAuthG7bBootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g7bTestPools(t, true, true, true))
	if err != nil || lib.g7b == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G7b mounted %v)", err, lib != nil && lib.g7b != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	if !strings.Contains(body, `pool="`+authG7bOAuthLoginPoolLabel+`"`) {
		t.Errorf("GET /metrics lacks the %s pool", authG7bOAuthLoginPoolLabel)
	}
	reasons := authwrite.ConnectReasons()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), 3*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d", otelsdk.ConnectFailuresMetric, got, want)
	}
	for _, r := range reasons {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG7bOAuthLoginPoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("oauth_login %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G7b audit decorator shares the G2 counter", authAuditEventsMetric, n)
	}
	assertNoG7bSecrets(t, "metrics", body)
}

// TestAuthG7bAuditAppendSurvivesExpiredRequest pins the G7b wiring's
// GovernanceAudit: the G4 decorator over the AUDIT pool (never the
// oauth_login pool), sharing the chain's counter, with an append on an
// expired request still running on a live bounded context.
func TestAuthG7bAuditAppendSurvivesExpiredRequest(t *testing.T) {
	_, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g7bTestPools(t, true, true, true))
	if err != nil || lib.chain == nil {
		t.Fatalf("applyAuthComputeWith() = %v (chain %v)", err, lib != nil && lib.chain != nil)
	}
	store, err := authG7bAuditStore(lib, authLibraryInputs{pools: g7bTestPools(t, true, true, true), log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("authG7bAuditStore: %v", err)
	}
	shared := lib.chain.audit.(*countingAuditAppender)
	if store.counted.counter != shared.counter {
		t.Fatal("the G7b audit decorator does not share the chain's audit counter")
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
	if _, err := authG7bAuditStore(lib, authLibraryInputs{pools: g7bTestPools(t, true, false, true), log: slog.New(slog.DiscardHandler)}); err == nil {
		t.Fatal("authG7bAuditStore without the audit pool = nil error, want a refusal")
	}
}

// TestAuthG7bUnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to
// the seam's own route list (api.AuthG7bRoutes): every route appears
// once, and the WARN names no other /api/ route.
func TestAuthG7bUnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	warnAuthG7bUnmounted(slog.New(slog.NewTextHandler(&buf, nil)), []string{authwrite.OAuthLoginDSNEnv})
	text := buf.String()
	routes := api.AuthG7bRoutes()
	if len(routes) != 4 {
		t.Fatalf("seam routes = %d, want the four G7b routes", len(routes))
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

// TestBootWiresAuthG7bThroughBuild pins that build() mounts the G7b
// library when the G2 DSNs and the oauth_login DSN are in the
// environment.
func TestBootWiresAuthG7bThroughBuild(t *testing.T) {
	stubAuthPoolOpen(t)
	restoreOtelGlobal(t)
	bootFlag(t, true)
	t.Setenv(localAuthEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(authwrite.OAuthLoginDSNEnv, g7bOAuthTestDSN)
	t.Setenv(oidcBearerAudienceEnv, "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	if b.libraryAuth == nil || b.libraryAuth.g7b == nil {
		t.Fatal("build() did not mount the G7b library with the G2 and oauth_login DSNs set")
	}
	if rec := g7bRequest(b.handler, "GET /api/v0/auth/oidc/login", func(*http.Request) {}); strings.Contains(rec.Body.String(), "auth compute store is not configured") {
		t.Fatalf("GET oidc/login through build() = %d %q, want the mounted library", rec.Code, rec.Body.String())
	}
}
