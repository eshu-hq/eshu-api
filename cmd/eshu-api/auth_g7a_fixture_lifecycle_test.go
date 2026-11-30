// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// g7aSessionCookie returns the session cookie value an ACS answer set, or
// "" when it set none.
func g7aSessionCookie(header http.Header) string {
	for _, c := range (&http.Response{Header: header}).Cookies() {
		if strings.HasSuffix(c.Name, "eshu_session") && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

// g7aLogin runs a full login on start (the login start) and acs (the
// ACS) for nameID and returns the ACS recorder's status and headers.
func g7aLogin(t *testing.T, start, acs http.Handler, idp *g7aIdP, nameID, query string) (int, http.Header) {
	t.Helper()
	rec, login := g7aStart(t, start, query)
	if login == nil {
		t.Fatalf("login start = %d, want the IdP redirect", rec.Code)
	}
	out := g7aRaw(acs, g7aACS(*login, idp.response(t, g7aAssertion{requestID: login.requestID, nameID: nameID}), nil))
	return out.Code, out.Header()
}

// TestFixture_AuthG7aReadYourWrites pins the read-your-writes chain across
// pools on one dest: the AuthnRequest the login start writes through the
// saml_login pool is consumed by the next request's ACS on the same pool,
// and the browser session that ACS mints on saml_login is resolved by the
// very next request on the G2 session pool (GET
// /api/v0/auth/browser-session answers 200 for the SAML subject, with the
// tenant's sign-in policy lifetime). Every auth library pool is
// primary-pinned, so no standby can serve the follow-up a stale row.
func TestFixture_AuthG7aReadYourWrites(t *testing.T) {
	core, calls := failingCore(t)
	f := newG7aFixture(t)
	idp := newG7aIdP(t)
	dest, _, _ := g7aDest(t, core.URL, g7aFixtureEnv(t, f, idp))
	status, header := g7aLogin(t, dest, dest, idp, g7aNameAdmin, "")
	if status != http.StatusCreated {
		t.Fatalf("ACS = %d, want the 201 JSON session", status)
	}
	session := g7aSessionCookie(header)
	if session == "" {
		t.Fatal("the ACS set no session cookie")
	}
	rec := g7aRaw(dest, g7aCase{method: http.MethodGet, path: "/api/v0/auth/browser-session", apply: func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: session})
	}})
	var body struct {
		Auth struct {
			Mode         string `json:"mode"`
			SubjectClass string `json:"subject_class"`
			TenantID     string `json:"tenant_id"`
			AllScopes    bool   `json:"all_scopes"`
		} `json:"auth"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET browser-session with the minted cookie = %d (decode err %v), want 200", rec.Code, err)
	}
	if body.Auth.Mode != "browser_session" || body.Auth.SubjectClass != "external_saml" || body.Auth.TenantID != "t-active" || !body.Auth.AllScopes {
		t.Errorf("session read back = %+v, want the all-scopes external_saml session in t-active", body.Auth)
	}
	if n := g7aCount(t, f.owner, `SELECT count(*) FROM browser_sessions WHERE subject_class = 'external_saml'
AND absolute_expires_at - issued_at = interval '86400 seconds'`); n != 1 {
		t.Errorf("SAML sessions with the t-active policy lifetime = %d, want 1 (the sign-in policy override is honoured)", n)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG7aStartOnOneReplicaCallbackOnTheOther pins that SAML
// flow state lives in Postgres only (ruling section 3): two dest replicas
// with separate pools on one database, and every login started on one is
// completed by an ACS on the other, in both directions, for the 303 and
// the 201 shapes. Each AuthnRequest row is consumed exactly once, and the
// sessions belong to the right subjects. No stickiness is needed.
func TestFixture_AuthG7aStartOnOneReplicaCallbackOnTheOther(t *testing.T) {
	core, calls := failingCore(t)
	f := newG7aFixture(t)
	idp := newG7aIdP(t)
	env := g7aFixtureEnv(t, f, idp)
	a, _, _ := g7aDest(t, core.URL, env)
	b, _, _ := g7aDest(t, core.URL, env)
	for _, leg := range []struct {
		name       string
		start, acs http.Handler
		nameID     string
		query      string
		status     int
	}{
		{"a_to_b_303", a, b, g7aNameAdmin, "?return_to=" + url.QueryEscape(g7aReturnTo), http.StatusSeeOther},
		{"b_to_a_201", b, a, g7aNameReader, "", http.StatusCreated},
		{"a_to_b_201", a, b, g7aNameReader, "", http.StatusCreated},
		{"b_to_a_303", b, a, g7aNameAdmin, "?return_to=" + url.QueryEscape(g7aReturnTo), http.StatusSeeOther},
	} {
		status, header := g7aLogin(t, leg.start, leg.acs, idp, leg.nameID, leg.query)
		if status != leg.status || g7aSessionCookie(header) == "" {
			t.Errorf("%s: ACS = %d (session cookie %v), want %d with a session", leg.name, status, g7aSessionCookie(header) != "", leg.status)
		}
	}
	if n := g7aCount(t, f.owner, `SELECT count(*) FROM identity_saml_authn_requests WHERE status = 'consumed' AND consumed_at IS NOT NULL`); n != 4 {
		t.Errorf("consumed AuthnRequests = %d, want 4", n)
	}
	if n := g7aCount(t, f.owner, `SELECT count(*) FROM identity_saml_authn_requests WHERE status <> 'consumed'`); n != 0 {
		t.Errorf("unconsumed AuthnRequests = %d, want 0", n)
	}
	for _, s := range []struct {
		subject string
		all     bool
	}{{g2Hash("subject-" + g7aAdminUser), true}, {g2Hash("subject-u1"), false}} {
		if n := g7aCount(t, f.owner, `SELECT count(*) FROM browser_sessions WHERE subject_class = 'external_saml'
AND subject_id_hash = $1 AND all_scopes = $2`, s.subject, s.all); n != 2 {
			t.Errorf("sessions for subject (all_scopes %v) = %d, want 2", s.all, n)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG7aReplayRejected pins one-shot consumption on both
// sides: the second ACS post of the exact same SAMLResponse and RelayState
// is refused with the library's 401 (the AuthnRequest is already consumed:
// request_not_found) by the dest and by the reference, the audit rows and
// table state match, and only the first post minted a session. A replay
// on a second dest replica is refused the same way.
func TestFixture_AuthG7aReplayRejected(t *testing.T) {
	core, _ := failingCore(t)
	p := newG7aPair(t, core.URL)
	second, _, _ := g7aDest(t, core.URL, g7aFixtureEnv(t, p.dest, p.idp))
	for _, side := range []struct {
		name    string
		h, also http.Handler
		owner   *sql.DB
	}{{"dest", p.destH, second, p.dest.owner}, {"reference", p.refH, p.refH, p.ref.owner}} {
		rec, login := g7aStart(t, side.h, "")
		if login == nil {
			t.Fatalf("%s login start = %d, want the IdP redirect", side.name, rec.Code)
		}
		acs := g7aACS(*login, p.idp.response(t, g7aAssertion{requestID: login.requestID, nameID: g7aNameAdmin}), nil)
		g3AppendedAudit(t, side.owner)
		first := g7aDo(t, side.h, side.owner, acs)
		if first.status != http.StatusCreated || len(first.audit) != 1 || !strings.Contains(first.audit[0], "|allowed|sso_login_authenticated|") {
			t.Fatalf("%s first ACS = %d audit %v, want the 201 and one allowed login row", side.name, first.status, first.audit)
		}
		for i, h := range []http.Handler{side.h, side.also} {
			again := g7aDo(t, h, side.owner, acs)
			if again.status != http.StatusUnauthorized || len(again.headers["Set-Cookie"]) != 0 {
				t.Errorf("%s replay %d = %d (cookies %d), want the library 401 and no session", side.name, i, again.status, len(again.headers["Set-Cookie"]))
			}
			if len(again.audit) != 1 || !strings.Contains(again.audit[0], "|denied|request_not_found|") {
				t.Errorf("%s replay %d audit = %v, want one denied request_not_found row", side.name, i, again.audit)
			}
		}
		if n := g7aCount(t, side.owner, `SELECT count(*) FROM browser_sessions WHERE subject_class = 'external_saml'`); n != 1 {
			t.Errorf("%s: %d SAML sessions after the replays, want exactly one", side.name, n)
		}
	}
	if d := g5bStateDiff(g7aState(t, p.dest.owner), g7aState(t, p.ref.owner)); d != "" {
		t.Errorf("table state differs after the replays: %s", d)
	}
}
