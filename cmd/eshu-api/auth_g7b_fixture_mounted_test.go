// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Mounted G7b login-guard fixture (eshu-hq/eshu-api#609): the strict
// idpegress login client end to end through the mounted oauth_login mux,
// against the census role. The provider is env-file configured, so the
// login start resolves it without the DB-backed revision read (which the
// census names but does not grant; a leg reaching it would fail here
// with 42501 under the census role). The start's own statements — the
// provider upsert and the state insert — are inside the 122-grant census.
//
// The mixed-DNS leg cannot be expressed through the shipped client (it
// has no resolver seam by design); TestLoginClientRejectsMixedDNSAnswer
// pins it through the same guarded builder in internal/idpegress.

// g7bMockIdP is an in-process OIDC issuer on loopback with a hit counter.
type g7bMockIdP struct {
	*httptest.Server
	discovery atomic.Int64
}

// newG7bMockIdP serves a discovery document whose issuer is the server's
// own loopback URL, so the strict guard must refuse it (http scheme and a
// non-global host) before any dial.
func newG7bMockIdP(t *testing.T) *g7bMockIdP {
	t.Helper()
	idp := &g7bMockIdP{}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		idp.discovery.Add(1)
		base := idp.URL
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q,"userinfo_endpoint":%q,"response_types_supported":["code"],"subject_types_supported":["public"],"id_token_signing_alg_values_supported":["RS256"],"scopes_supported":["openid"]}`,
			base, base+"/authorize", base+"/token", base+"/jwks", base+"/userinfo")
	})
	idp.Server = httptest.NewServer(mux)
	t.Cleanup(idp.Close)
	return idp
}

// g7bMountedEnv is the fixture boot environment: the G2 pools, the
// oauth_login pool under its census role, and a live OIDC config file
// pointing at the mock issuer.
func g7bMountedEnv(t *testing.T, f *g7bFixture, issuer string) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env[authwrite.OAuthLoginDSNEnv] = f.oauthDSN
	path := filepath.Join(t.TempDir(), "oidc.json")
	conf := fmt.Sprintf(`{"version":1,"providers":[{"provider_config_id":"pc-g7b-mounted","issuer_url":%q,"client_id":"eshu-fixture","redirect_url":"https://eshu.example.invalid/api/v0/auth/oidc/callback","scopes":["openid"],"tenant_id":"t-active","workspace_id":"w-1"}]}`, issuer)
	if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
		t.Fatalf("write OIDC config: %v", err)
	}
	env["ESHU_AUTH_OIDC_CONFIG_FILE"] = path
	return env
}

// g7bMountedBoot boots one dest replica the production way and requires
// the G7b mux mounted.
func g7bMountedBoot(t *testing.T, core string, env map[string]string) http.Handler {
	t.Helper()
	restoreOtelGlobal(t)
	cfg, err := authwrite.LoadConfig(bootEnv(env))
	if err != nil {
		t.Fatalf("authwrite.LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("authwrite.Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	srv := api.NewServer(core, g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g7b == nil {
		t.Fatal("fixture boot did not mount the G7b library")
	}
	return srv.Handler("")
}

// g7bLoginStart serves one OIDC login start for the fixture provider.
func g7bLoginStart(h http.Handler) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet,
		"/api/v0/auth/oidc/login?provider_config_id=pc-g7b-mounted&tenant_id=t-active&workspace_id=w-1&return_to=/console", nil)
	req.Header.Set("X-Correlation-ID", "corr-g7b-mounted")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// g7bStateRows counts the OIDC login state rows through the owner handle.
func g7bStateRows(t *testing.T, f *g7bFixture) int {
	t.Helper()
	var n int
	if err := f.owner.QueryRowContext(context.Background(),
		"SELECT count(*) FROM identity_oidc_login_states").Scan(&n); err != nil {
		t.Fatalf("count state rows: %v", err)
	}
	return n
}

// TestFixture_AuthG7bMountedLoginGuard pins the mounted guard in both
// directions. Strict (the shipped client, no override): the login start
// writes its state row under the census role, then discovery toward the
// loopback issuer is denied before any dial — no redirect, zero issuer
// hits. Positive control (the _test.go-only permissive client): the same
// start discovers the mock issuer, redirects to its authorize endpoint,
// and writes a second state row — still inside the census grants, or the
// oauth_login role would have refused the SQL.
func TestFixture_AuthG7bMountedLoginGuard(t *testing.T) {
	core, calls := failingCore(t)
	idp := newG7bMockIdP(t)
	f := newG7bFixture(t)
	env := g7bMountedEnv(t, f, idp.URL)

	strict := g7bMountedBoot(t, core.URL, env)
	rec := g7bLoginStart(strict)
	if rec.Code == http.StatusFound {
		t.Fatalf("strict login start redirected to %q, want the guard denial", rec.Header().Get("Location"))
	}
	if strings.Contains(rec.Body.String(), "auth compute store is not configured") {
		t.Fatalf("strict login start = %d %q, want the mounted library, not the G1 local 503", rec.Code, rec.Body.String())
	}
	if got := idp.discovery.Load(); got != 0 {
		t.Errorf("strict login start: issuer discovery hits = %d, want 0 (denied before the dial)", got)
	}
	if got := g7bStateRows(t, f); got != 1 {
		t.Errorf("strict login start: state rows = %d, want 1 (the start reached discovery inside the census)", got)
	}

	overrideG7bLoginClient(t, &http.Client{}, nil)
	permissive := g7bMountedBoot(t, core.URL, env)
	rec = g7bLoginStart(permissive)
	if rec.Code != http.StatusFound {
		t.Fatalf("permissive login start = %d %q, want the 302 authorize redirect", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, idp.URL+"/authorize?") {
		t.Errorf("permissive login start Location = %q, want the mock authorize endpoint", loc)
	}
	if got := idp.discovery.Load(); got != 1 {
		t.Errorf("permissive login start: issuer discovery hits = %d, want 1", got)
	}
	if got := g7bStateRows(t, f); got != 2 {
		t.Errorf("permissive login start: state rows = %d, want 2", got)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("mounted dest contacted core %d times, want 0", n)
	}
}
