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

// TestFixture_AuthG6aDifferential drives every credential class (tenant
// admin cookie with and without CSRF, non-admin, expired, revoked,
// cross-tenant admin, shared key, scoped tokens, none) on every G6a
// spelling (the six routes and their slash twins) through the dest boot
// and the owner-backed reference mux, each on its own identically seeded
// database in the same order, then the denial shapes (g6aDenialCases), and
// requires identical status, observable headers, normalized body,
// governance audit rows, and table state after every request. Every route
// must have answered 2xx on the dest at least once, so a harness that
// denies everything cannot pass. The dest core origin counts calls: none
// of the G6a requests reaches it, and the flag-off control fails closed
// locally with 503 backend_unavailable (unconfigured) and zero core
// contact. Failure output names the case, never a URL beyond the
// fixture path.
func TestFixture_AuthG6aDifferential(t *testing.T) {
	core, calls := failingCore(t)
	p := newG6aPair(t, core.URL)
	successes := map[string]bool{}
	destAppends := 0
	compare := func(name string, c g4Case) g2Answer {
		want := g6aDo(t, p.refH, p.ref.owner, c)
		got := g6aDo(t, p.destH, p.dest.owner, c)
		if d := diffG2(got, want); d != "" {
			t.Errorf("%s: %s", name, d)
		}
		if d := g5bStateDiff(g6aState(t, p.dest.owner), g6aState(t, p.ref.owner)); d != "" {
			t.Fatalf("%s: table state differs: %s", name, d)
		}
		destAppends += len(got.audit)
		return got
	}
	for _, r := range g6aRoutes() {
		for _, spelled := range []string{r.path, r.path + "/"} {
			for _, c := range g4Creds() {
				got := compare(r.method+" "+spelled+" ["+c.name+"]", g6aCase(r.method, spelled, r.body, c))
				if got.status >= 200 && got.status < 300 {
					successes[r.method+" "+r.path] = true
				}
			}
		}
	}
	for _, c := range g6aDenialCases() {
		compare(c.method+" "+c.path+" ["+c.name+"]", c)
	}
	for _, r := range g6aRoutes() {
		if !successes[r.method+" "+r.path] {
			t.Errorf("success leg %s %s never answered 2xx on the dest; the fixture is not exercising the library", r.method, r.path)
		}
	}
	if destAppends == 0 {
		t.Fatal("the dest appended no audit rows; the G6a legs are not exercising the wiring appender")
	}
	if n := auditCounter(t, p.lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v on a live store, want 0", n)
	}
	if n := auditCounter(t, p.lib, "ok"); n < float64(destAppends) {
		t.Errorf("audit counter result=ok = %v, want >= %d appended rows", n, destAppends)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the G6a routes, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offAns := g6aDo(t, off.Handler(""), p.dest.owner, g6aCase(http.MethodPost, "/api/v0/auth/admin/role-assignments", g6aGrantBody(g6aMember, "r-reader"),
		g4Case{name: "control", apply: bearer(g2FixtureKey)}))
	assertAuthFlagOffFailClosed(t, offAns.status, offAns.body, core, calls)
}

// TestFixture_AuthG6aStoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: every credential class on every G6a route answers the
// same on both, never a 2xx, and the dest never falls back to core. A
// second leg takes down only the admin_write pool: the chain still resolves
// on the live session pool, and the library's own store-failure answer
// reaches the client, never a 2xx, never the relay, never the pool address
// or role, and no table changes.
func TestFixture_AuthG6aStoreDown(t *testing.T) {
	f := newG6aFixture(t)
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
	env := g6aFixtureEnv(t, f)
	for _, k := range []string{"ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN", "ESHU_API_AUTH_ADMIN_WRITE_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g6aDest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, r := range g6aRoutes() {
		for _, c := range g4Creds() {
			c = g6aCase(r.method, r.path, r.body, c)
			want := g6aDo(t, ref, f.owner, c)
			got := g6aDo(t, dest, f.owner, c)
			if d := diffG2(got, want); d != "" {
				t.Errorf("store down %s %s [%s]: %s", r.method, r.path, c.name, d)
			}
			if got.status >= 200 && got.status < 300 {
				t.Errorf("store down %s %s [%s] = %d, want a denial or a store failure", r.method, r.path, c.name, got.status)
			}
		}
	}

	partial := g6aFixtureEnv(t, f)
	partial["ESHU_API_AUTH_ADMIN_WRITE_DSN"] = deadHost(partial["ESHU_API_AUTH_ADMIN_WRITE_DSN"])
	half, _, _ := g6aDest(t, core.URL, partial)
	before := g6aState(t, f.owner)
	for _, r := range g6aRoutes() {
		for _, c := range []g4Case{
			{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)},
			{name: "shared_key", apply: bearer(g2FixtureKey)},
			{name: "no_credential", apply: func(*http.Request) {}},
		} {
			c = g6aCase(r.method, r.path, r.body, c)
			got := g6aDo(t, half, f.owner, c)
			if got.status >= 200 && got.status < 300 {
				t.Errorf("admin_write down %s %s [%s] = %d, want a store failure or a denial", r.method, r.path, c.name, got.status)
			}
			if strings.Contains(got.body, "127.0.0.1") || strings.Contains(got.body, f.awRole) {
				t.Errorf("admin_write down %s %s [%s] leaks the pool address or role", r.method, r.path, c.name)
			}
		}
	}
	if d := g5bStateDiff(g6aState(t, f.owner), before); d != "" {
		t.Errorf("admin_write down: the tables changed: %s", d)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
