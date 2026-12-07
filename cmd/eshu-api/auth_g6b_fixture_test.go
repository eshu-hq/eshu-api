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

// TestFixture_AuthG6bDifferential drives every credential class on every
// G6b spelling (the four routes, two creates, and the slash twin the
// provider-config loop registers for each) through the dest boot and the
// owner-backed reference mux, each on its own identically seeded database
// in the same order, then the edge cases (g6bEdgeCases: cross tenant,
// duplicate key, kind mismatch, unknown and no-op revert, and the
// existing-id 500 finding), and requires identical status, observable
// headers, normalized body, governance audit rows, and table state after
// every request. Every route must have answered 2xx on the dest at least
// once, so a harness that denies everything cannot pass. The dest core
// origin counts calls: none of the G6b requests reaches it, and the
// flag-off control fails closed locally with 503 backend_unavailable
// (unconfigured) and zero core contact. Failure output is
// redacted: no body secret is printed.
func TestFixture_AuthG6bDifferential(t *testing.T) {
	core, calls := failingCore(t)
	p := newG6bPair(t, core.URL)
	successes := map[string]bool{}
	destAppends := 0
	compare := func(name string, c g4Case) g2Answer {
		want := g6bDo(t, p.refH, p.ref.owner, c)
		got := g6bDo(t, p.destH, p.dest.owner, c)
		if d := diffG6b(got, want); d != "" {
			t.Errorf("%s: %s", name, d)
		}
		if d := g5bStateDiff(g6bState(t, p.dest.owner), g6bState(t, p.ref.owner)); d != "" {
			t.Fatalf("%s: table state differs: %s", name, d)
		}
		destAppends += len(got.audit)
		return got
	}
	for _, r := range g6bRoutes() {
		for _, spelled := range []string{r.path, r.path + "/"} {
			for _, c := range g4Creds() {
				c = g6bCase(spelled, r.body, c)
				got := compare("POST "+spelled+" ["+c.name+"]", c)
				if spelled == r.path && got.status >= 200 && got.status < 300 {
					successes[r.path+" "+r.body] = true
				}
			}
		}
	}
	for _, r := range g6bRoutes() {
		if !successes[r.path+" "+r.body] {
			t.Errorf("success leg POST %s never answered 2xx on the dest; the fixture is not exercising the library", r.path)
		}
	}
	for _, e := range g6bEdgeCases() {
		if got := compare(e.name, e.c); got.status != e.status {
			t.Errorf("%s: dest = %d, want %d on both sides", e.name, got.status, e.status)
		}
	}
	if destAppends == 0 {
		t.Fatal("the dest appended no audit rows; the legs are not exercising the wiring appender")
	}
	if n := auditCounter(t, p.lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v on a live store, want 0", n)
	}
	if n := auditCounter(t, p.lib, "ok"); n < float64(destAppends) {
		t.Errorf("audit counter result=ok = %v, want >= %d appended rows", n, destAppends)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the G6b routes, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offAns := g6bDo(t, off.Handler(""), p.dest.owner, g6bCase("/api/v0/auth/admin/provider-configs/"+g6bSeed+"/disable", `{}`,
		g4Case{name: "control", apply: bearer(g2FixtureKey)}))
	assertAuthFlagOffFailClosed(t, offAns.status, offAns.body, calls)
}

// TestFixture_AuthG6bStoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: every credential class on every G6b route answers the
// same on both, never a 2xx, and the dest never falls back to core. A
// second leg takes down only the provider_write pool: the chain still
// resolves on the live session pool, and the library's own store-failure
// answer reaches the client, never a 2xx, never the relay, never the pool
// address or role, and no table changes.
func TestFixture_AuthG6bStoreDown(t *testing.T) {
	f := newG6bFixture(t, testDEK(t))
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
	env := g6bFixtureEnv(t, f)
	for _, k := range []string{"ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN", "ESHU_API_AUTH_PROVIDER_WRITE_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g6bDest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, r := range g6bRoutes() {
		for _, c := range g4Creds() {
			c = g6bCase(r.path, r.body, c)
			want := g6bDo(t, ref, f.owner, c)
			got := g6bDo(t, dest, f.owner, c)
			if d := diffG6b(got, want); d != "" {
				t.Errorf("store down POST %s [%s]: %s", r.path, c.name, d)
			}
			if got.status >= 200 && got.status < 300 {
				t.Errorf("store down POST %s [%s] = %d, want a denial or a store failure", r.path, c.name, got.status)
			}
		}
	}

	partial := g6bFixtureEnv(t, f)
	partial["ESHU_API_AUTH_PROVIDER_WRITE_DSN"] = deadHost(partial["ESHU_API_AUTH_PROVIDER_WRITE_DSN"])
	half, _, _ := g6bDest(t, core.URL, partial)
	before := g6bState(t, f.owner)
	failures := 0
	for _, r := range g6bRoutes() {
		for _, c := range []g4Case{
			{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)},
			{name: "shared_key", apply: bearer(g2FixtureKey)},
			{name: "no_credential", apply: func(*http.Request) {}},
		} {
			c = g6bCase(r.path, r.body, c)
			got := g6bDo(t, half, f.owner, c)
			if got.status >= 200 && got.status < 300 {
				t.Errorf("provider_write down POST %s [%s] = %d, want a store failure or a denial", r.path, c.name, got.status)
			}
			if got.status >= 500 {
				failures++
			}
			if strings.Contains(got.body, "127.0.0.1") || strings.Contains(got.body, f.pwRole) {
				t.Errorf("provider_write down POST %s [%s] leaks the pool address or role", r.path, c.name)
			}
		}
	}
	if failures == 0 {
		t.Error("provider_write down: no request answered a store failure; the admin legs never reached the dead pool")
	}
	if d := g5bStateDiff(g6bState(t, f.owner), before); d != "" {
		t.Errorf("provider_write down: the tables changed: %s", d)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
