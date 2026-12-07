// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// g7aACSLeg is one ACS shape: how the test IdP answers the side's own
// login start, and the status both sides must give.
type g7aACSLeg struct {
	name string
	// query is the login start's query (return_to).
	query string
	// form builds the ACS form from the side's login redirect; nil posts
	// the IdP's answer for nameID under the login's RelayState.
	form   func(t *testing.T, idp *g7aIdP, login g7aLoginRedirect) string
	nameID string
	shape  g7aAssertion
	status int
}

// g7aACSLegs are the ACS success and denial shapes: an admin login with a
// return_to (the 303 with both session cookies), a reader login without
// one (the 201 JSON session, permission catalog enforced), and every
// denial the library owns: an unknown subject (no_grants), an unsigned
// assertion, a foreign signer, a wrong audience, an expired window, a
// RelayState that names no request, a malformed SAMLResponse, and a form
// with neither field.
func g7aACSLegs() []g7aACSLeg {
	foreign := func(t *testing.T, _ *g7aIdP, login g7aLoginRedirect) string {
		return acsForm(login.relayState, newG7aIdP(t).response(t, g7aAssertion{requestID: login.requestID, nameID: g7aNameAdmin}))
	}
	return []g7aACSLeg{
		{name: "admin_303", query: "?return_to=" + url.QueryEscape(g7aReturnTo), nameID: g7aNameAdmin, status: http.StatusSeeOther},
		{name: "reader_201", nameID: g7aNameReader, status: http.StatusCreated},
		{name: "unsafe_return_to_201", query: "?return_to=" + url.QueryEscape("//evil.invalid/x"), nameID: g7aNameAdmin, status: http.StatusCreated},
		{name: "stranger_no_grants", nameID: g7aNameStranger, status: http.StatusUnauthorized},
		{name: "unsigned", nameID: g7aNameAdmin, shape: g7aAssertion{unsigned: true}, status: http.StatusUnauthorized},
		{name: "foreign_signer", form: foreign, status: http.StatusUnauthorized},
		{name: "wrong_audience", nameID: g7aNameAdmin, shape: g7aAssertion{audience: "https://other.g7a.invalid/sp"}, status: http.StatusUnauthorized},
		{name: "expired", nameID: g7aNameAdmin, shape: g7aAssertion{expired: true}, status: http.StatusUnauthorized},
		{name: "unknown_relay_state", form: func(t *testing.T, idp *g7aIdP, login g7aLoginRedirect) string {
			return acsForm("relay-g7a-none", idp.response(t, g7aAssertion{requestID: login.requestID, nameID: g7aNameAdmin}))
		}, status: http.StatusUnauthorized},
		{name: "malformed_response", form: func(_ *testing.T, _ *g7aIdP, login g7aLoginRedirect) string {
			return acsForm(login.relayState, "not-base64-%%%")
		}, status: http.StatusUnauthorized},
		{name: "empty_form", form: func(*testing.T, *g7aIdP, g7aLoginRedirect) string { return "x=1" }, status: http.StatusBadRequest},
	}
}

// g7aRunACS runs leg on one side: a login start, then the ACS post, and
// returns both comparable answers.
func g7aRunACS(t *testing.T, h http.Handler, owner *sql.DB, idp *g7aIdP, leg g7aACSLeg) (g2Answer, g2Answer) {
	t.Helper()
	rec, login := g7aStart(t, h, leg.query)
	start := g7aAnswer(t, rec, owner)
	if login == nil {
		t.Fatalf("%s: login start = %d, want the IdP redirect", leg.name, rec.Code)
	}
	form := ""
	if leg.form != nil {
		form = leg.form(t, idp, *login)
	} else {
		a := leg.shape
		a.requestID, a.nameID = login.requestID, leg.nameID
		form = acsForm(login.relayState, idp.response(t, a))
	}
	acs := g7aDo(t, h, owner, g7aCase{method: http.MethodPost, path: g7aBase + "/acs", form: form})
	return start, acs
}

// TestFixture_AuthG7aDifferential drives the three SAML routes through the
// dest boot and the owner-backed reference mux, each on its own
// identically seeded database in the same order, and requires identical
// status, observable headers (Location and Set-Cookie included, the
// per-request AuthnRequest, RelayState and cookie values masked),
// normalized body, governance audit rows, and table state after every
// request:
//
//   - metadata (#193) for every credential class, an unknown provider (the
//     DB-provider fallback, which reads the revision join), and a provider
//     of another kind;
//   - login (#192) with and without return_to, an unsafe return_to, an
//     unknown provider, and three credential classes (all public);
//   - ACS (#365) on every success and denial shape of g7aACSLegs, each on
//     the side's own login start (the request IDs are per side), plus an
//     unknown-provider ACS.
//
// The success legs must succeed on the dest, so a harness that denies
// everything cannot pass. The dest core origin counts calls: none of the
// SAML requests reaches it, and the flag-off control fails closed locally
// with 503 backend_unavailable (unconfigured) and zero core contact.
// Failure output is redacted.
func TestFixture_AuthG7aDifferential(t *testing.T) {
	core, calls := failingCore(t)
	p := newG7aPair(t, core.URL)
	destAppends := 0
	check := func(name string, got, want g2Answer) {
		t.Helper()
		if d := diffG7a(got, want); d != "" {
			t.Errorf("%s: %s", name, d)
		}
		if d := g5bStateDiff(g7aState(t, p.dest.owner), g7aState(t, p.ref.owner)); d != "" {
			t.Fatalf("%s: table state differs: %s", name, d)
		}
		destAppends += len(got.audit)
	}
	compare := func(name string, c g7aCase) g2Answer {
		t.Helper()
		want := g7aDo(t, p.refH, p.ref.owner, c)
		got := g7aDo(t, p.destH, p.dest.owner, c)
		check(name, got, want)
		return got
	}
	for _, c := range g4Creds() {
		got := compare("GET metadata ["+c.name+"]", g7aCase{method: http.MethodGet, path: g7aBase + "/metadata", query: c.query, apply: c.apply})
		if got.status != http.StatusOK || !strings.Contains(got.body, g7aSPEntity) {
			t.Errorf("GET metadata [%s] = %d, want the SP metadata on every credential class", c.name, got.status)
		}
	}
	for _, e := range []struct {
		name, method, path, query string
		status                    int
	}{
		{"metadata_unknown_provider", http.MethodGet, "/api/v0/auth/saml/providers/pc-g7a-none/metadata", "", http.StatusNotFound},
		{"metadata_other_kind", http.MethodGet, "/api/v0/auth/saml/providers/pc-act/metadata", "", http.StatusNotFound},
		{"login_unknown_provider", http.MethodGet, "/api/v0/auth/saml/providers/pc-g7a-none/login", "", http.StatusNotFound},
		{"acs_unknown_provider", http.MethodPost, "/api/v0/auth/saml/providers/pc-g7a-none/acs", "", http.StatusUnauthorized},
	} {
		c := g7aCase{method: e.method, path: e.path, query: e.query}
		if e.method == http.MethodPost {
			c.form = acsForm("relay-g7a-x", "eA==")
		}
		if got := compare(e.name, c); got.status != e.status {
			t.Errorf("%s: dest = %d, want %d on both sides", e.name, got.status, e.status)
		}
	}
	for _, c := range []g4Case{
		{name: "no_credential", apply: func(*http.Request) {}},
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)},
	} {
		got := compare("GET login ["+c.name+"]", g7aCase{method: http.MethodGet, path: g7aBase + "/login", query: "?return_to=" + url.QueryEscape(g7aReturnTo), apply: c.apply})
		if got.status != http.StatusFound || len(got.headers["Location"]) != 1 || !strings.HasPrefix(got.headers["Location"][0], g7aIdPSSO+"?") {
			t.Errorf("GET login [%s] = %d %v, want the 302 to the IdP", c.name, got.status, got.headers["Location"])
		}
	}
	for _, leg := range g7aACSLegs() {
		wantStart, want := g7aRunACS(t, p.refH, p.ref.owner, p.idp, leg)
		gotStart, got := g7aRunACS(t, p.destH, p.dest.owner, p.idp, leg)
		check("login for ACS "+leg.name, gotStart, wantStart)
		check("ACS "+leg.name, got, want)
		if got.status != leg.status {
			t.Errorf("ACS %s: dest = %d, want %d on both sides", leg.name, got.status, leg.status)
		}
		if leg.status == http.StatusSeeOther && (len(got.headers["Set-Cookie"]) != 2 || strings.Join(got.headers["Location"], "") != g7aReturnTo) {
			t.Errorf("ACS %s: headers %v, want both session cookies and the return_to Location", leg.name, redactG7a(strings.Join(got.headers["Set-Cookie"], ";")))
		}
		// The ACS appends one login row on every outcome past the form
		// check; the form refusal (400) runs before the first append
		// (core query/saml_handler.go:215-225).
		if wantRows := map[bool]int{true: 0, false: 1}[leg.status == http.StatusBadRequest]; len(got.audit) != wantRows {
			t.Errorf("ACS %s: dest appended %d audit rows, want %d", leg.name, len(got.audit), wantRows)
		}
		if len(gotStart.audit) != 0 {
			t.Errorf("login for ACS %s: dest appended %d audit rows, want none", leg.name, len(gotStart.audit))
		}
	}
	if n := g7aCount(t, p.dest.owner, `SELECT count(*) FROM browser_sessions WHERE subject_class = 'external_saml'`); n != 3 {
		t.Errorf("dest minted %d SAML sessions, want 3 (admin 303, reader 201, unsafe return_to 201)", n)
	}
	if destAppends == 0 {
		t.Fatal("the dest appended no audit rows; the legs are not exercising the wiring appender")
	}
	if n := auditCounter(t, p.lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v on a live store, want 0", n)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the SAML routes, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offRec := g7aRaw(off.Handler(""), g7aCase{method: http.MethodGet, path: g7aBase + "/metadata"})
	assertAuthFlagOffFailClosed(t, offRec.Code, offRec.Body.String(), core, calls)
}

// TestFixture_AuthG7aStoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: metadata, login, and ACS answer the same on both
// sides, never a 2xx or 3xx, and the dest never falls back to core. A
// second leg takes down only the saml_login pool: the chain still resolves
// on the live session pool, and the library's own store-failure answer
// reaches the client (never a 2xx or 3xx, never the relay, never the pool
// address or role), and no table changes.
func TestFixture_AuthG7aStoreDown(t *testing.T) {
	f := newG7aFixture(t)
	idp := newG7aIdP(t)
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
	acs := g7aCase{method: http.MethodPost, path: g7aBase + "/acs", form: acsForm("relay-g7a-down", idp.response(t, g7aAssertion{requestID: "id-down", nameID: g7aNameAdmin}))}
	cases := []g7aCase{
		{method: http.MethodGet, path: g7aBase + "/metadata"},
		{method: http.MethodGet, path: g7aBase + "/login", query: "?return_to=" + url.QueryEscape(g7aReturnTo)},
		acs,
	}
	env := g7aFixtureEnv(t, f, idp)
	for _, k := range []string{"ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN", "ESHU_API_AUTH_SAML_LOGIN_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g7aDest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, c := range cases {
		want := g7aDo(t, ref, f.owner, c)
		got := g7aDo(t, dest, f.owner, c)
		if d := diffG7a(got, want); d != "" {
			t.Errorf("store down %s %s: %s", c.method, c.path, d)
		}
		if got.status < 400 {
			t.Errorf("store down %s %s = %d, want a store failure or a denial", c.method, c.path, got.status)
		}
	}

	partial := g7aFixtureEnv(t, f, idp)
	partial["ESHU_API_AUTH_SAML_LOGIN_DSN"] = deadHost(partial["ESHU_API_AUTH_SAML_LOGIN_DSN"])
	half, _, _ := g7aDest(t, core.URL, partial)
	before := g7aState(t, f.owner)
	failures := 0
	for _, c := range cases {
		for _, cred := range []func(*http.Request){func(*http.Request) {}, csrfCookie(g2CookieValid, "csrf-"+g2CookieValid), bearer(g2FixtureKey)} {
			c.apply = cred
			rec := g7aRaw(half, c)
			if rec.Code < 400 {
				t.Errorf("saml_login down %s %s = %d, want a store failure", c.method, c.path, rec.Code)
			}
			if rec.Code >= 500 {
				failures++
			}
			if body := rec.Body.String(); strings.Contains(body, "127.0.0.1") || strings.Contains(body, f.slRole) {
				t.Errorf("saml_login down %s %s leaks the pool address or role", c.method, c.path)
			}
		}
	}
	if failures == 0 {
		t.Error("saml_login down: no request answered a store failure; the legs never reached the dead pool")
	}
	if d := g5bStateDiff(g7aState(t, f.owner), before); d != "" {
		t.Errorf("saml_login down: the tables changed: %s", d)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
