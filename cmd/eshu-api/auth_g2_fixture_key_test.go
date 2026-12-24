// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// TestFixture_AuthG2EmptyKeyNeverServesAValidCookie pins the A2 guard on
// a live store: with both G2 DSNs set and an empty shared key (no
// scoped-token file), a valid session cookie never gets 200 on any G2
// spelling; the lane refuses to mount the library and answers the G1
// local 503 with zero audit rows. A bare empty-key server without pools
// likewise answers the G1 local 503, never 200.
//
// Three controls keep it honest: a keyed dest serves that same cookie 200
// (the cookie is valid), the library built with the empty key serves it
// 200 too (the hazard the guard closes is real), and the unmounted empty-key
// server fails closed with 503 and zero core contact.
func TestFixture_AuthG2EmptyKeyNeverServesAValidCookie(t *testing.T) {
	f := newG2Fixture(t)
	_, calls := failingCore(t)
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	valid := g2Case{name: "cookie_valid", apply: cookie("__Host-eshu_session", g2CookieValid)}

	keyed, _ := g2Dest(t, env)
	if got := g2Do(t, keyed, f.owner, "/api/v0/auth/browser-session", valid); got.status != http.StatusOK {
		t.Fatalf("positive control: keyed dest = %d %q, want 200 (the cookie must be valid)", got.status, got.body)
	}
	unguarded := g2ReferenceKey(t, f.owner, env, "")
	if got := g2Do(t, unguarded, f.owner, "/api/v0/auth/browser-session", valid); got.status != http.StatusOK {
		t.Fatalf("hazard probe: the empty-key library = %d %q, want 200 (dev-mode open)", got.status, got.body)
	}

	empty, mounted := g2EmptyKeyDest(t, env)
	off := api.NewServer("").Handler("")
	for _, path := range g2Paths {
		for _, c := range []g2Case{valid, {name: "no_credential", apply: func(*http.Request) {}}} {
			got := g2Do(t, empty, f.owner, path, c)
			if got.status == http.StatusOK {
				t.Errorf("empty key with pools: GET %s [%s] = 200 %q, want never 200", path, c.name, got.body)
			}
			if got.status != http.StatusServiceUnavailable {
				t.Errorf("empty key with pools: GET %s [%s] = %d %q, want the G1 local 503", path, c.name, got.status, got.body)
			}
			if len(got.audit) != 0 {
				t.Errorf("empty key with pools: GET %s [%s] appended audit rows %v, want none", path, c.name, got.audit)
			}
			ctl := g2Do(t, off, f.owner, path, c)
			if ctl.status != http.StatusServiceUnavailable {
				t.Errorf("unmounted, empty key: GET %s [%s] = %d, want the G1 local 503", path, c.name, ctl.status)
			}
			if len(ctl.audit) != 0 {
				t.Errorf("unmounted, empty key: GET %s [%s] appended audit rows %v, want none", path, c.name, ctl.audit)
			}
		}
	}
	if mounted {
		t.Error("empty-key boot mounted the G2 library")
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("core contacted %d times, want 0", n)
	}
}

// g2EmptyKeyDest boots one dest replica the production way with an empty
// shared key and reports whether the boot mounted the G2 library.
func g2EmptyKeyDest(t *testing.T, env map[string]string) (http.Handler, bool) {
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
	srv := api.NewServer("")
	lib, err := applyAuthComputeWith(srv, bootEnv(env), "", pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil {
		t.Fatal("flag-on boot returned no library holder")
	}
	return srv.Handler(""), lib.g2 != nil
}

// assertAuthFlagOffFailClosed pins P8 zero-relay semantics for a flag-OFF auth
// control request: the server fails closed locally with 503 backend_unavailable
// (reason unconfigured) and never contacts core. A positive control probes core
// directly to prove failingCore and coreCalls genuinely observe HTTP requests.
func assertAuthFlagOffFailClosed(t *testing.T, status int, body string, core *httptest.Server, coreCalls *atomic.Int64) {
	t.Helper()
	if core == nil {
		t.Fatal("assertAuthFlagOffFailClosed: core server must not be nil")
	}
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "backend_unavailable") || !strings.Contains(body, "unconfigured") {
		t.Fatalf("flag-off control = %d %q, want 503 backend_unavailable (unconfigured)", status, body)
	}
	if n := coreCalls.Load(); n != 0 {
		t.Fatalf("flag-off control reached core %d times, want 0", n)
	}
	resp, err := core.Client().Get(core.URL)
	if err != nil {
		t.Fatalf("positive control GET %s: %v", core.URL, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Fatalf("positive control status = %d, want %d", resp.StatusCode, http.StatusTeapot)
	}
	if n := coreCalls.Load(); n != 1 {
		t.Fatalf("positive control coreCalls = %d, want 1", n)
	}
	coreCalls.Store(0)
}

// TestAuthGFlagOffControlsFailClosed pins that every auth-G2..G7a differential
// fixture's flag-OFF control route fails closed locally with 503
// backend_unavailable (unconfigured) and zero core contact under P8 zero-relay
// semantics, without requiring a live PostgreSQL cluster.
func TestAuthGFlagOffControlsFailClosed(t *testing.T) {
	t.Parallel()

	core, calls := failingCore(t)
	h := api.NewServer(g2FixtureKey).Handler("")
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		apply  func(*http.Request)
	}{
		{"G2", http.MethodGet, "/api/v0/auth/profile", "", bearer(g2FixtureKey)},
		{"G3", http.MethodGet, "/api/v0/auth/admin/roles", "", bearer(g2FixtureKey)},
		{"G4", http.MethodGet, "/api/v0/auth/local/api-tokens", "", bearer(g2FixtureKey)},
		{"G5a", http.MethodPost, g5aLoginPath, g5aLoginBody("g5a-nobody", g5aPassword, "", ""), g5aNoCred},
		{"G5b", http.MethodPost, "/api/v0/auth/local/users/" + g5bTarget + "/disable", `{}`, bearer(g2FixtureKey)},
		{"G6a", http.MethodPost, "/api/v0/auth/admin/role-assignments", g6aGrantBody(g6aMember, "r-reader"), bearer(g2FixtureKey)},
		{"G6b", http.MethodPost, "/api/v0/auth/admin/provider-configs/" + g6bSeed + "/disable", `{}`, bearer(g2FixtureKey)},
		{"G6c", http.MethodGet, "/api/v0/auth/admin/provider-configs", "", bearer(g2FixtureKey)},
		{"G6d", http.MethodPost, g6dTestPath(g6dOIDC), `{}`, bearer(g2FixtureKey)},
		{"G7a", http.MethodGet, g7aBase + "/metadata", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.apply != nil {
				tc.apply(req)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			assertAuthFlagOffFailClosed(t, rec.Code, rec.Body.String(), core, calls)
		})
	}
}
