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

// TestFixture_AuthG6dDifferential drives every credential class on every
// G6d spelling (test-connection and enable on g6dOIDC, and the slash twin
// the provider-config loop registers for each) through the dest boot and
// the owner-backed reference mux, each on its own identically seeded
// database in the same order and against the same in-process mock IdP,
// then the edge cases (g6dEdgeCases: every provider kind, the closed-port
// issuer, login readiness, cross tenant both ways, unknown and
// revision-less configs, a repeat enable), and requires identical status,
// observable headers, normalized body, governance audit rows, and table
// state after every request. Both routes must have answered 2xx on the
// dest (test-connection with ok=true) at least once, so a harness that
// denies everything cannot pass, and the mock IdP must have seen OIDC
// discovery, a SAML metadata fetch, and a GitHub API root probe. The dest
// core origin counts calls: none of the G6d requests reaches it, and the
// flag-off control fails closed locally with 503 backend_unavailable
// (unconfigured) and zero core contact. Failure output is
// redacted: no body secret is printed.
func TestFixture_AuthG6dDifferential(t *testing.T) {
	core, calls := failingCore(t)
	p := newG6dPair(t, core.URL)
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
	successes := map[string]bool{}
	for _, path := range g6dRoutes() {
		for _, spelled := range []string{path, path + "/"} {
			for _, c := range g4Creds() {
				c = g6bCase(spelled, `{}`, c)
				got := compare("POST "+spelled+" ["+c.name+"]", c)
				if spelled == path && got.status == http.StatusOK && g6dOKFlag(got.body) != "false" {
					successes[path] = true
				}
			}
		}
	}
	for _, path := range g6dRoutes() {
		if !successes[path] {
			t.Errorf("success leg POST %s never answered a passing 200 on the dest; the fixture is not exercising the library", path)
		}
	}
	for _, e := range g6dEdgeCases() {
		got := compare(e.name, e.c)
		if got.status != e.status {
			t.Errorf("%s: dest = %d, want %d on both sides", e.name, got.status, e.status)
		}
		if e.ok != "" && g6dOKFlag(got.body) != e.ok {
			t.Errorf("%s: dest ok=%q, want %q on both sides", e.name, g6dOKFlag(got.body), e.ok)
		}
	}
	if p.idp.discovery.Load() == 0 || p.idp.saml.Load() == 0 || p.idp.github.Load() == 0 {
		t.Errorf("mock IdP hits: discovery %d, saml metadata %d, github %d; want every probe kind to reach it",
			p.idp.discovery.Load(), p.idp.saml.Load(), p.idp.github.Load())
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
		t.Fatalf("dest contacted core %d times on the G6d routes, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offAns := g6bDo(t, off.Handler(""), p.dest.owner, g6bCase(g6dTestPath(g6dOIDC), `{}`, g4Case{name: "control", apply: bearer(g2FixtureKey)}))
	assertAuthFlagOffFailClosed(t, offAns.status, offAns.body, core, calls)
}

// TestFixture_AuthG6dStoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: every credential class on both G6d routes answers the
// same on both, never a 2xx, and the dest never falls back to core. A
// second leg takes down only the provider_probe pool: the chain still
// resolves on the live session pool, and the library's own store-failure
// answer reaches the client (test-connection 500, enable the failed-test
// 400), never a 2xx, never the relay, never the pool address or role, no
// table changes, and the probe never reaches the IdP (the material read
// fails first).
func TestFixture_AuthG6dStoreDown(t *testing.T) {
	idp := newG6dIdP(t, "")
	f := newG6dFixture(t, testDEK(t), idp)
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
	env := g6dFixtureEnv(t, f)
	for _, k := range []string{"ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN", "ESHU_API_AUTH_PROVIDER_PROBE_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g6dDest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, path := range g6dRoutes() {
		for _, c := range g4Creds() {
			c = g6bCase(path, `{}`, c)
			want := g6bDo(t, ref, f.owner, c)
			got := g6bDo(t, dest, f.owner, c)
			if d := diffG6b(got, want); d != "" {
				t.Errorf("store down POST %s [%s]: %s", path, c.name, d)
			}
			if got.status >= 200 && got.status < 300 {
				t.Errorf("store down POST %s [%s] = %d, want a denial or a store failure", path, c.name, got.status)
			}
		}
	}

	partial := g6dFixtureEnv(t, f)
	partial["ESHU_API_AUTH_PROVIDER_PROBE_DSN"] = deadHost(partial["ESHU_API_AUTH_PROVIDER_PROBE_DSN"])
	half, _, _ := g6dDest(t, core.URL, partial)
	before := g6bState(t, f.owner)
	hits := idp.discovery.Load()
	failures := 0
	for _, path := range g6dRoutes() {
		for _, c := range []g4Case{
			{name: "cookie_admin", apply: g6dAdmin},
			{name: "shared_key", apply: bearer(g2FixtureKey)},
			{name: "no_credential", apply: func(*http.Request) {}},
		} {
			c = g6bCase(path, `{}`, c)
			got := g6bDo(t, half, f.owner, c)
			if got.status >= 200 && got.status < 300 {
				t.Errorf("provider_probe down POST %s [%s] = %d, want a store failure or a denial", path, c.name, got.status)
			}
			if got.status >= 500 {
				failures++
			}
			if strings.Contains(got.body, "127.0.0.1") || strings.Contains(got.body, f.ppRole) {
				t.Errorf("provider_probe down POST %s [%s] leaks the pool address or role", path, c.name)
			}
		}
	}
	if failures == 0 {
		t.Error("provider_probe down: no request answered a store failure; the admin legs never reached the dead pool")
	}
	if d := g5bStateDiff(g6bState(t, f.owner), before); d != "" {
		t.Errorf("provider_probe down: the tables changed: %s", d)
	}
	if got := idp.discovery.Load(); got != hits {
		t.Errorf("provider_probe down: the IdP saw %d discovery requests, want none (the material read fails first)", got-hits)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
