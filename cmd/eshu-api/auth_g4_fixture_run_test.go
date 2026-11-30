// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// g4Case is one G4 request: a route spelling, a body, and a credential.
type g4Case struct {
	name   string
	method string
	path   string
	query  string
	body   string
	apply  func(*http.Request)
}

// csrfCookie sets a session cookie and, when csrf is non-empty, the CSRF
// header core checks on unsafe methods.
func csrfCookie(value, csrf string) func(*http.Request) {
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: value})
		if csrf != "" {
			r.Header.Set("X-Eshu-CSRF", csrf)
		}
	}
}

// g4Request builds the request a case describes.
func (c g4Case) request() *http.Request {
	var body *strings.Reader
	if c.body != "" {
		body = strings.NewReader(c.body)
	}
	var req *http.Request
	if body != nil {
		req = httptest.NewRequest(c.method, c.path+c.query, body)
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(c.method, c.path+c.query, nil)
	}
	req.Header.Set("X-Correlation-ID", "corr-g4-fixture")
	c.apply(req)
	return req
}

// g4Do runs one case and returns its comparable answer (body and
// Set-Cookie normalized for per-request randomness) with the audit rows it
// appended on owner, which it then deletes.
func g4Do(t *testing.T, h http.Handler, owner *sql.DB, c g4Case) g2Answer {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, c.request())
	a := g2Answer{status: rec.Code, headers: map[string][]string{}, body: normalizeG4(rec.Body.String())}
	for _, k := range g2Headers {
		if v := rec.Header().Values(k); len(v) > 0 {
			out := make([]string, len(v))
			for i, s := range v {
				out[i] = normalizeG4Cookie(s)
			}
			a.headers[k] = out
		}
	}
	a.audit = g3AppendedAudit(t, owner)
	return a
}

var (
	g4Timestamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)
	g4Secret    = regexp.MustCompile(`"(api_token|csrf_token)":"[^"]+"`)
	g4TokenID   = regexp.MustCompile(`"token_id":"([^"]+)"`)
	g4CookieVal = regexp.MustCompile(`^((?:__Host-)?eshu_(?:session|csrf))=([^;]+)`)
	g4Expires   = regexp.MustCompile(`Expires=[^;]+`)
)

// normalizeG4 replaces the values each side mints on its own (session,
// CSRF and API token secrets, minted token ids, and wall-clock times) with
// placeholders; every other byte stays.
func normalizeG4(body string) string {
	body = g4Secret.ReplaceAllString(body, `"$1":"<secret>"`)
	body = g4TokenID.ReplaceAllStringFunc(body, func(m string) string {
		if strings.HasPrefix(m, `"token_id":"tok-`) {
			return m
		}
		return `"token_id":"<minted>"`
	})
	return g4Timestamp.ReplaceAllString(body, "<ts>")
}

// normalizeG4Cookie replaces a minted session or CSRF cookie value and the
// Expires attribute; a clearing cookie (empty value) stays as it is.
func normalizeG4Cookie(v string) string {
	v = g4CookieVal.ReplaceAllString(v, "$1=<minted>")
	return g4Expires.ReplaceAllString(v, "Expires=<t>")
}

// g4State is a comparable digest of the two tables the G4 routes write,
// identity-free and clock-free: one line per row, sorted.
func g4State(t *testing.T, owner *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	var lines []string
	collect := func(query string) {
		rows, err := owner.QueryContext(ctx, query)
		if err != nil {
			t.Fatalf("state query: %v", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatalf("state scan: %v", err)
			}
			lines = append(lines, line)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("state rows: %v", err)
		}
	}
	collect(`SELECT concat_ws('|', 'session', tenant_id, workspace_id, policy_revision_hash, subject_class, all_scopes,
revoked_at IS NOT NULL) FROM browser_sessions`)
	collect(`SELECT concat_ws('|', 'token', CASE WHEN token_id LIKE 'tok-%' THEN token_id ELSE '<minted>' END, token_class,
tenant_id, workspace_id, COALESCE(user_id, ''), status, revoked_at IS NOT NULL, COALESCE(display_label, ''))
FROM identity_token_metadata`)
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// g4Future is a fixed expiry for request bodies, so both sides answer the
// same expires_at before normalization.
var g4Future = time.Now().UTC().Add(72 * time.Hour).Truncate(time.Second).Format(time.RFC3339)

// g4TokenBody is a personal-token create body naming u-1 in t-active/w-1.
func g4TokenBody(label string) string {
	return `{"token_class":"personal","user_id":"u-1","tenant_id":"t-active","workspace_id":"w-1","display_label":"` +
		label + `","expires_at":"` + g4Future + `"}`
}

// g4RotateBody is a rotate body in t-active/w-1.
var g4RotateBody = `{"tenant_id":"t-active","workspace_id":"w-1","expires_at":"` + g4Future + `"}`

// g4RevokeBody is a revoke body in t-active/w-1. The shared key carries no
// tenant, so its revoke scope comes from the body; a cookie's comes from
// the session.
const g4RevokeBody = `{"tenant_id":"t-active","workspace_id":"w-1"}`

// g4Creds is every credential class the ruling names, with the denial
// shapes around it: CSRF missing and wrong, expired, revoked, non-admin,
// cross-tenant, scoped tokens, and none.
func g4Creds() []g4Case {
	return []g4Case{
		{name: "no_credential", apply: func(*http.Request) {}},
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "shared_key_with_tenant", query: "?tenant_id=t-active&workspace_id=w-1", apply: bearer(g2FixtureKey)},
		{name: "cookie_admin_no_csrf", apply: csrfCookie(g2CookieValid, "")},
		{name: "cookie_admin_bad_csrf", apply: csrfCookie(g2CookieValid, "csrf-wrong")},
		{name: "cookie_non_admin", apply: csrfCookie(g2CookieNarrow, "csrf-"+g2CookieNarrow)},
		{name: "cookie_expired", apply: csrfCookie(g2CookieExpired, "csrf-"+g2CookieExpired)},
		{name: "cookie_revoked", apply: csrfCookie(g2CookieRevoked, "csrf-"+g2CookieRevoked)},
		{name: "cookie_cross_tenant_admin", apply: csrfCookie(g3CookieOther, "csrf-"+g3CookieOther)},
		{name: "scoped_token_valid", apply: bearer(g2TokenValid)},
		{name: "scoped_token_expired", apply: bearer(g2TokenExpired)},
		{name: "bearer_junk", apply: bearer("esk_g4_unknown")},
		// The all-scopes cookie with its CSRF last: on DELETE it revokes
		// the session, on PATCH it moves it, so every other class runs
		// against the seeded state first.
		{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)},
	}
}

// g4Route is one G4 route spelling with the body its writes send.
type g4Route struct {
	method, path, body string
}

// g4Routes are the seven routes, in an order that keeps the seeded
// sessions alive until the session writes: the token routes first, then
// session create, switch, and logout.
func g4Routes() []g4Route {
	return []g4Route{
		{http.MethodGet, "/api/v0/auth/local/api-tokens", ""},
		{http.MethodPost, "/api/v0/auth/local/api-tokens", g4TokenBody("g4-diff")},
		{http.MethodPost, "/api/v0/auth/local/api-tokens/" + g4TokenRotate + "/rotate", g4RotateBody},
		{http.MethodPost, "/api/v0/auth/local/api-tokens/" + g4TokenRevoke + "/revoke", g4RevokeBody},
		{http.MethodPost, "/api/v0/auth/browser-session", ""},
		{http.MethodPatch, "/api/v0/auth/browser-session/context", `{"tenant_id":"t-active","workspace_id":"w-2"}`},
		{http.MethodDelete, "/api/v0/auth/browser-session", ""},
	}
}

// g4CrossTenantCases are the cross-tenant probes on rows of the other
// tenant: a t-active admin cookie revoking and rotating t-xtn's token, and
// a t-xtn admin cookie revoking t-active's and listing tokens. The t-xtn
// cookie switching into t-active is the matrix PATCH row for
// cookie_cross_tenant_admin, which runs after every other t-xtn leg.
func g4CrossTenantCases() []g4Case {
	active := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	other := csrfCookie(g3CookieOther, "csrf-"+g3CookieOther)
	return []g4Case{
		{name: "xtn_revoke_by_active", method: http.MethodPost, path: "/api/v0/auth/local/api-tokens/tok-xtn/revoke", body: g4RevokeBody, apply: active},
		{name: "xtn_rotate_by_active", method: http.MethodPost, path: "/api/v0/auth/local/api-tokens/tok-xtn/rotate", body: g4RotateBody, apply: active},
		{name: "active_revoke_by_xtn", method: http.MethodPost, path: "/api/v0/auth/local/api-tokens/tok-0/revoke", body: `{}`, apply: other},
		{name: "active_list_by_xtn", method: http.MethodGet, path: "/api/v0/auth/local/api-tokens", apply: other},
	}
}
