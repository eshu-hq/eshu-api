// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// TestFixture_AuthG2EmptyKeyNeverServesAValidCookie pins the A2 guard on
// a live store: with the flag on, both G2 DSNs set, and an empty shared
// key (no scoped-token file), a valid session cookie never gets 200 on
// any G2 spelling. Flag off with the same empty key answers 401 (the D8
// gate fails closed), so a flag-ON 200 would widen access on the flip.
//
// Three controls keep it honest: a keyed dest serves that same cookie 200
// (the cookie is valid), the library built with the empty key serves it
// 200 too (the hazard the guard closes is real), and the flag-off lane
// answers 401 with zero core contact.
func TestFixture_AuthG2EmptyKeyNeverServesAValidCookie(t *testing.T) {
	f := newG2Fixture(t)
	core, calls := failingCore(t)
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	valid := g2Case{name: "cookie_valid", apply: cookie("__Host-eshu_session", g2CookieValid)}

	keyed, _ := g2Dest(t, core.URL, env)
	if got := g2Do(t, keyed, f.owner, "/api/v0/auth/browser-session", valid); got.status != http.StatusOK {
		t.Fatalf("positive control: keyed dest = %d %q, want 200 (the cookie must be valid)", got.status, got.body)
	}
	unguarded := g2ReferenceKey(t, f.owner, env, "")
	if got := g2Do(t, unguarded, f.owner, "/api/v0/auth/browser-session", valid); got.status != http.StatusOK {
		t.Fatalf("hazard probe: the empty-key library = %d %q, want 200 (dev-mode open)", got.status, got.body)
	}

	empty, mounted := g2EmptyKeyDest(t, core.URL, env)
	off := api.NewServer(core.URL, "").Handler("")
	for _, path := range g2Paths {
		for _, c := range []g2Case{valid, {name: "no_credential", apply: func(*http.Request) {}}} {
			got := g2Do(t, empty, f.owner, path, c)
			if got.status == http.StatusOK {
				t.Errorf("flag on, empty key: GET %s [%s] = 200 %q, want never 200", path, c.name, got.body)
			}
			if got.status != http.StatusServiceUnavailable {
				t.Errorf("flag on, empty key: GET %s [%s] = %d %q, want the G1 local 503", path, c.name, got.status, got.body)
			}
			if len(got.audit) != 0 {
				t.Errorf("flag on, empty key: GET %s [%s] appended audit rows %v, want none", path, c.name, got.audit)
			}
			if ctl := g2Do(t, off, f.owner, path, c); ctl.status != http.StatusUnauthorized {
				t.Errorf("flag off, empty key: GET %s [%s] = %d, want the D8 401", path, c.name, ctl.status)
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
func g2EmptyKeyDest(t *testing.T, core string, env map[string]string) (http.Handler, bool) {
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
	srv := api.NewServer(core, "")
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
