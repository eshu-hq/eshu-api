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

// TestFixture_AuthG5bDifferential drives every credential class on every
// G5b spelling (the ten routes and the slash twins their loops register)
// through the dest boot and the owner-backed reference mux, each on its
// own identically seeded database in the same order, and requires
// identical status, observable headers, normalized body, governance audit
// rows, and table state after every request. Every route must have
// answered 2xx on the dest at least once, so a harness that denies
// everything cannot pass. The dest core origin counts calls: none of the
// G5b requests reaches it, and the flag-off control fails closed locally
// with 503 backend_unavailable (unconfigured) and zero core contact. The
// sign-in policy legs (g5bPolicyLegs) pin that the
// identity_write role reads the tenant policy: invitation create fails
// open on a read error. Failure output is redacted: no body secret is
// printed.
func TestFixture_AuthG5bDifferential(t *testing.T) {
	core, calls := failingCore(t)
	p := newG5bPair(t, core.URL)
	successes := map[string]bool{}
	destAppends := 0
	for _, r := range g5bRoutes() {
		spellings := []string{r.path}
		if r.slash {
			spellings = append(spellings, r.path+"/")
		}
		for _, spelled := range spellings {
			for _, c := range g4Creds() {
				c = g5bCase(spelled, r.body, c)
				name := "POST " + spelled + " [" + c.name + "]"
				want := g5bDo(t, p.refH, p.ref.owner, c)
				got := g5bDo(t, p.destH, p.dest.owner, c)
				if d := diffG5b(got, want); d != "" {
					t.Errorf("%s: %s", name, d)
				}
				if d := g5bStateDiff(g5bState(t, p.dest.owner), g5bState(t, p.ref.owner)); d != "" {
					t.Fatalf("%s: table state differs: %s", name, d)
				}
				if got.status >= 200 && got.status < 300 {
					successes[r.path] = true
				}
				destAppends += len(got.audit)
			}
		}
	}
	g5bPolicyLegs(t, p)
	for _, r := range g5bRoutes() {
		if !successes[r.path] {
			t.Errorf("success leg POST %s never answered 2xx on the dest; the fixture is not exercising the library", r.path)
		}
	}
	if destAppends == 0 {
		t.Fatal("the dest appended no audit rows; the operator and setup legs are not exercising the wiring appender")
	}
	if n := auditCounter(t, p.lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v on a live store, want 0", n)
	}
	if n := auditCounter(t, p.lib, "ok"); n < float64(destAppends) {
		t.Errorf("audit counter result=ok = %v, want >= %d appended rows", n, destAppends)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the G5b routes, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offAns := g5bDo(t, off.Handler(""), p.dest.owner, g5bCase("/api/v0/auth/local/users/"+g5bTarget+"/disable", `{}`,
		g4Case{name: "control", apply: bearer(g2FixtureKey)}))
	assertAuthFlagOffFailClosed(t, offAns.status, offAns.body, calls)
}

// TestFixture_AuthG5bStoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: every credential class on every G5b route answers the
// same on both, never a 2xx, and the dest never falls back to core. A
// second leg takes down only the identity_write pool: the chain still
// resolves on the live session pool, and the library's own store-failure
// answer reaches the client, never a 2xx, never the relay, never the pool
// address or role, and no table changes.
func TestFixture_AuthG5bStoreDown(t *testing.T) {
	f := newG5bFixture(t, testDEK(t))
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
	env := g5bFixtureEnv(t, f)
	for _, k := range []string{"ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN", "ESHU_API_AUTH_IDENTITY_WRITE_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g5bDest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, r := range g5bRoutes() {
		for _, c := range g4Creds() {
			c = g5bCase(r.path, r.body, c)
			want := g5bDo(t, ref, f.owner, c)
			got := g5bDo(t, dest, f.owner, c)
			if d := diffG5b(got, want); d != "" {
				t.Errorf("store down POST %s [%s]: %s", r.path, c.name, d)
			}
			if got.status >= 200 && got.status < 300 {
				t.Errorf("store down POST %s [%s] = %d, want a denial or a store failure", r.path, c.name, got.status)
			}
		}
	}

	partial := g5bFixtureEnv(t, f)
	partial["ESHU_API_AUTH_IDENTITY_WRITE_DSN"] = deadHost(partial["ESHU_API_AUTH_IDENTITY_WRITE_DSN"])
	half, _, _ := g5bDest(t, core.URL, partial)
	before := g5bState(t, f.owner)
	for _, r := range g5bRoutes() {
		for _, c := range []g4Case{
			{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)},
			{name: "shared_key", apply: bearer(g2FixtureKey)},
			{name: "no_credential", apply: func(*http.Request) {}},
		} {
			c = g5bCase(r.path, r.body, c)
			got := g5bDo(t, half, f.owner, c)
			if got.status >= 200 && got.status < 300 {
				t.Errorf("identity_write down POST %s [%s] = %d, want a store failure or a denial", r.path, c.name, got.status)
			}
			if strings.Contains(got.body, "127.0.0.1") || strings.Contains(got.body, f.iwRole) {
				t.Errorf("identity_write down POST %s [%s] leaks the pool address or role", r.path, c.name)
			}
		}
	}
	if d := g5bStateDiff(g5bState(t, f.owner), before); d != "" {
		t.Errorf("identity_write down: the tables changed: %s", d)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
