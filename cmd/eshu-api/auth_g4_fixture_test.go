// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// TestFixture_AuthG4Differential drives every credential class on every G4
// spelling (the seven routes and their trailing-slash twins), plus the
// cross-tenant probes, through the dest boot and the owner-backed
// reference mux, each on its own identically seeded database in the same
// order, and requires identical status, observable headers, normalized
// body, governance audit rows, and table state after every request. Every
// route must have answered 2xx on the dest at least once, so a harness
// that denies everything cannot pass. The dest core origin counts calls:
// none of the G4 requests reaches it, and the flag-off control fails
// closed locally with 503 backend_unavailable (unconfigured) and zero
// core contact.
func TestFixture_AuthG4Differential(t *testing.T) {
	core, calls := failingCore(t)
	p := newG4Pair(t, core.URL)
	var cases []g4Case
	cases = append(cases, g4CrossTenantCases()...)
	for _, r := range g4Routes() {
		for _, spelled := range []string{r.path, r.path + "/"} {
			for _, c := range g4Creds() {
				c.name = r.method + " " + spelled + " [" + c.name + "]"
				c.method, c.path, c.body = r.method, spelled, r.body
				cases = append(cases, c)
			}
		}
	}
	successes := map[string]bool{}
	destAppends := 0
	for _, c := range cases {
		want := g4Do(t, p.refH, p.ref.owner, c)
		got := g4Do(t, p.destH, p.dest.owner, c)
		if d := diffG2(got, want); d != "" {
			t.Errorf("%s: %s", c.name, d)
		}
		if g, w := g4State(t, p.dest.owner), g4State(t, p.ref.owner); g != w {
			t.Fatalf("%s: dest state\n%s\nreference state\n%s", c.name, g, w)
		}
		if got.status >= 200 && got.status < 300 {
			successes[c.method+" "+strings.TrimSuffix(c.path, "/")] = true
		}
		destAppends += len(got.audit)
	}
	for _, r := range g4Routes() {
		if !successes[r.method+" "+r.path] {
			t.Errorf("success leg %s %s never answered 2xx on the dest; the fixture is not exercising the library", r.method, r.path)
		}
	}
	if destAppends == 0 {
		t.Fatal("the dest appended no audit rows; the denial and token legs are not exercising the appenders")
	}
	if n := auditCounter(t, p.lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v on a live store, want 0", n)
	}
	if n := auditCounter(t, p.lib, "ok"); n < float64(destAppends) {
		t.Errorf("audit counter result=ok = %v, want >= %d appended rows", n, destAppends)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the G4 routes, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offAns := g4Do(t, off.Handler(""), p.dest.owner, g4Case{
		name: "control", method: http.MethodGet,
		path: "/api/v0/auth/local/api-tokens", apply: bearer(g2FixtureKey),
	})
	assertAuthFlagOffFailClosed(t, offAns.status, offAns.body, core, calls)
}

// TestFixture_AuthG4StoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: every credential class on every G4 route answers the
// same on both, never a 2xx, and the dest never falls back to core. A
// second leg takes down only the session_write pool: the chain still
// resolves on the live session pool, and the library's own store-failure
// answer reaches the client, never a 2xx, never the relay, and never the
// pool address or role.
func TestFixture_AuthG4StoreDown(t *testing.T) {
	f := newG4Fixture(t)
	core, calls := failingCore(t)
	live := hostPort(t, f.sessionDSN)
	deadHost := func(dsn string) string {
		if hostPort(t, dsn) != live {
			t.Fatalf("fixture DSNs do not share one host")
		}
		dead := strings.Replace(dsn, "@"+live+"/", "@127.0.0.1:1/", 1)
		if dead == dsn {
			t.Fatalf("fixture DSN carries no user@host to rewrite")
		}
		return dead
	}
	env := g4FixtureEnv(t, f)
	for _, k := range []string{"ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN", "ESHU_API_AUTH_SESSION_WRITE_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g4Dest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, r := range g4Routes() {
		for _, c := range g4Creds() {
			c.method, c.path, c.body = r.method, r.path, r.body
			want := g4Do(t, ref, f.owner, c)
			got := g4Do(t, dest, f.owner, c)
			if d := diffG2(got, want); d != "" {
				t.Errorf("store down %s %s [%s]: %s", r.method, r.path, c.name, d)
			}
			if got.status >= 200 && got.status < 300 {
				t.Errorf("store down %s %s [%s] = %d, want a denial or a store failure", r.method, r.path, c.name, got.status)
			}
		}
	}

	partial := g4FixtureEnv(t, f)
	partial["ESHU_API_AUTH_SESSION_WRITE_DSN"] = deadHost(partial["ESHU_API_AUTH_SESSION_WRITE_DSN"])
	half, _, _ := g4Dest(t, core.URL, partial)
	before := g4State(t, f.owner)
	for _, r := range g4Routes() {
		for _, c := range []g4Case{
			{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)},
			{name: "shared_key", apply: bearer(g2FixtureKey)},
			{name: "scoped_token_valid", apply: bearer(g2TokenValid)},
		} {
			c.method, c.path, c.body = r.method, r.path, r.body
			got := g4Do(t, half, f.owner, c)
			if got.status >= 200 && got.status < 300 {
				t.Errorf("session_write down %s %s [%s] = %d %q, want a store failure or a denial", r.method, r.path, c.name, got.status, got.body)
			}
			if strings.Contains(got.body, "127.0.0.1") || strings.Contains(got.body, f.swRole) {
				t.Errorf("session_write down %s %s [%s] leaks the pool address or role: %q", r.method, r.path, c.name, got.body)
			}
		}
	}
	if after := g4State(t, f.owner); after != before {
		t.Errorf("session_write down: the tables changed\nbefore\n%s\nafter\n%s", before, after)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
