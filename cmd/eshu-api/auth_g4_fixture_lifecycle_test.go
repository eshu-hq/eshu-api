// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// g4Raw runs one case on h and returns the raw recorder (no
// normalization), for the legs that reuse minted secrets.
func g4Raw(h http.Handler, c g4Case) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, c.request())
	return rec
}

// g4SessionCookie returns the minted session cookie of a session create
// answer and its CSRF secret from the body.
func g4SessionCookie(t *testing.T, rec *httptest.ResponseRecorder) (*http.Cookie, string) {
	t.Helper()
	var session *http.Cookie
	for _, c := range (&http.Response{Header: rec.Header()}).Cookies() {
		if strings.HasSuffix(c.Name, "eshu_session") && c.Value != "" {
			session = c
		}
	}
	var body struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || session == nil || body.CSRFToken == "" {
		t.Fatalf("session create answer has no session cookie or CSRF token (status %d, cookie %v, err %v)", rec.Code, session != nil, err)
	}
	return session, body.CSRFToken
}

// g4MintedToken returns the token id and the API token of a create or
// rotate answer.
func g4MintedToken(t *testing.T, rec *httptest.ResponseRecorder) (id, secret string) {
	t.Helper()
	var body struct {
		TokenID  string `json:"token_id"`
		APIToken string `json:"api_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusCreated || body.TokenID == "" || body.APIToken == "" {
		t.Fatalf("token answer = %d (err %v), want 201 with a token id and secret", rec.Code, err)
	}
	return body.TokenID, body.APIToken
}

func withCookie(c *http.Cookie, csrf string) func(*http.Request) {
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		if csrf != "" {
			r.Header.Set("X-Eshu-CSRF", csrf)
		}
	}
}

// TestFixture_AuthG4SessionTimeoutOverride pins that a session minted on
// the session_write pool honours the tenant sign-in-policy timeouts (the
// G3 seed gives t-active idle 3600s and absolute 86400s, core's defaults
// are 30m and 12h): the cookie Max-Age and the stored row carry the
// override, equal to the owner-backed reference. The control revokes the
// census SELECT on identity_sign_in_policies from the role: the library
// then silently falls back to the 12h default, so the grant is what
// carries the override.
func TestFixture_AuthG4SessionTimeoutOverride(t *testing.T) {
	core, calls := failingCore(t)
	p := newG4Pair(t, core.URL)
	create := g4Case{method: http.MethodPost, path: "/api/v0/auth/browser-session", apply: bearer(g2TokenValid)}
	maxAge := func(rec *httptest.ResponseRecorder) int {
		session, _ := g4SessionCookie(t, rec)
		return session.MaxAge
	}
	dest, ref := g4Raw(p.destH, create), g4Raw(p.refH, create)
	if dest.Code != http.StatusCreated || ref.Code != http.StatusCreated {
		t.Fatalf("session create = dest %d, reference %d, want 201", dest.Code, ref.Code)
	}
	if got, want := maxAge(dest), maxAge(ref); got != 86400 || want != 86400 {
		t.Fatalf("session Max-Age = dest %d, reference %d, want the t-active policy's 86400", got, want)
	}
	var idle, absolute float64
	if err := p.dest.owner.QueryRowContext(context.Background(), `SELECT extract(epoch FROM idle_expires_at - issued_at),
extract(epoch FROM absolute_expires_at - issued_at) FROM browser_sessions WHERE subject_class = 'user'
ORDER BY issued_at DESC LIMIT 1`).Scan(&idle, &absolute); err != nil {
		t.Fatalf("read minted session: %v", err)
	}
	if idle != 3600 || absolute != 86400 {
		t.Fatalf("minted session idle %vs absolute %vs, want the policy's 3600s and 86400s", idle, absolute)
	}
	mustExec(t, p.dest.owner, fmt.Sprintf("REVOKE SELECT (idle_timeout_seconds, absolute_timeout_seconds) ON identity_sign_in_policies FROM %s", p.dest.authRole))
	if control := g4Raw(p.destH, create); control.Code != http.StatusCreated || maxAge(control) != int((12*time.Hour).Seconds()) {
		t.Fatalf("control without the policy grant = %d Max-Age %d, want 201 with the 12h default", control.Code, maxAge(control))
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG4ReadYourWrites pins that a write committed on the
// session_write pool is visible to the very next request, whose credential
// resolves on the session pool: a minted cookie resolves on the G2 read at
// once, a workspace switch (of an all-scopes session) shows on the next
// read, a logout denies the
// cookie at once; a minted API token authenticates at once, a rotate
// denies the old token and admits the new one at once, and a revoke denies
// it at once. Every auth library pool is primary-pinned, so this holds on a
// replicated primary too.
func TestFixture_AuthG4ReadYourWrites(t *testing.T) {
	core, calls := failingCore(t)
	f := newG4Fixture(t)
	dest, _, _ := g4Dest(t, core.URL, g4FixtureEnv(t, f))
	read := func(apply func(*http.Request)) *httptest.ResponseRecorder {
		return g4Raw(dest, g4Case{method: http.MethodGet, path: "/api/v0/auth/browser-session", apply: apply})
	}
	created := g4Raw(dest, g4Case{method: http.MethodPost, path: "/api/v0/auth/browser-session", apply: bearer(g2TokenValid)})
	if created.Code != http.StatusCreated {
		t.Fatalf("session create = %d %q, want 201", created.Code, created.Body.String())
	}
	session, csrf := g4SessionCookie(t, created)
	if rec := read(withCookie(session, "")); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"workspace_id":"w-1"`) {
		t.Fatalf("minted cookie read = %d %q, want 200 in w-1", rec.Code, rec.Body.String())
	}
	// A switch needs an all-scopes session (core's switch SQL requires
	// all_scopes); a session minted from a scoped token is not one, so
	// the switch leg moves the seeded all-scopes cookie.
	admin := cookie("__Host-eshu_session", g2CookieValid)
	switched := g4Raw(dest, g4Case{
		method: http.MethodPatch, path: "/api/v0/auth/browser-session/context",
		body: `{"tenant_id":"t-active","workspace_id":"w-2"}`, apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid),
	})
	if switched.Code != http.StatusOK {
		t.Fatalf("switch = %d %q, want 200", switched.Code, switched.Body.String())
	}
	if rec := read(admin); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"workspace_id":"w-2"`) {
		t.Fatalf("read after switch = %d %q, want 200 in w-2", rec.Code, rec.Body.String())
	}
	if rec := g4Raw(dest, g4Case{method: http.MethodDelete, path: "/api/v0/auth/browser-session", apply: withCookie(session, csrf)}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d %q, want 204", rec.Code, rec.Body.String())
	}
	if rec := read(withCookie(session, "")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("read after logout = %d %q, want 401", rec.Code, rec.Body.String())
	}

	list := func(token string) int {
		return g4Raw(dest, g4Case{method: http.MethodGet, path: "/api/v0/auth/local/api-tokens", apply: bearer(token)}).Code
	}
	id, first := g4MintedToken(t, g4Raw(dest, g4Case{
		method: http.MethodPost, path: "/api/v0/auth/local/api-tokens",
		body: g4TokenBody("g4-ryw"), apply: bearer(g2FixtureKey),
	}))
	if code := list(first); code != http.StatusOK {
		t.Fatalf("minted token list = %d, want 200", code)
	}
	newID, second := g4MintedToken(t, g4Raw(dest, g4Case{
		method: http.MethodPost, path: "/api/v0/auth/local/api-tokens/" + id + "/rotate",
		body: g4RotateBody, apply: bearer(g2FixtureKey),
	}))
	if code := list(first); code != http.StatusUnauthorized {
		t.Fatalf("rotated-out token list = %d, want 401", code)
	}
	if code := list(second); code != http.StatusOK {
		t.Fatalf("rotated-in token list = %d, want 200", code)
	}
	if rec := g4Raw(dest, g4Case{
		method: http.MethodPost, path: "/api/v0/auth/local/api-tokens/" + newID + "/revoke",
		body: g4RevokeBody, apply: bearer(g2FixtureKey),
	}); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %q, want 204", rec.Code, rec.Body.String())
	}
	if code := list(second); code != http.StatusUnauthorized {
		t.Fatalf("revoked token list = %d, want 401", code)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
