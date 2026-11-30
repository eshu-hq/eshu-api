// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// g7aBase is the SAML route prefix of the seeded env provider.
const g7aBase = "/api/v0/auth/saml/providers/" + g7aProvider

// g7aHeaders are the library headers a client can observe on the SAML
// routes: the G2 set plus Location (the login and ACS redirects).
var g7aHeaders = append(append([]string(nil), g2Headers...), "Location")

// g7aCase is one SAML request: a method, a path and query, a form body
// (the ACS), and a credential.
type g7aCase struct {
	name   string
	method string
	path   string
	query  string
	form   string
	apply  func(*http.Request)
}

// request builds the request c describes.
func (c g7aCase) request() *http.Request {
	var req *http.Request
	if c.form != "" {
		req = httptest.NewRequest(c.method, c.path+c.query, strings.NewReader(c.form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(c.method, c.path+c.query, nil)
	}
	req.Header.Set("X-Correlation-ID", "corr-g7a-fixture")
	if c.apply != nil {
		c.apply(req)
	}
	return req
}

// g7aRaw serves c on h and returns the raw recorder.
func g7aRaw(h http.Handler, c g7aCase) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, c.request())
	return rec
}

var (
	g7aTraceID = regexp.MustCompile(`"(trace_id|span_id)":"[0-9a-f]+"`)
	g7aSecret  = regexp.MustCompile(`"(csrf_token|SAMLResponse|RelayState)":"[^"]*"`)
	// g7aRedirectParam matches the per-request redirect parameters in the
	// HTML body http.Redirect writes for a GET (the escaped Location).
	g7aRedirectParam = regexp.MustCompile(`(SAMLRequest|RelayState|Signature|SigAlg)=[^&"\s]+`)
)

// normalizeG7a replaces what each side mints on its own (the CSRF secret,
// the AuthnRequest and RelayState echoed in a redirect body, trace ids, and
// wall-clock times) with placeholders; every other byte stays.
func normalizeG7a(body string) string {
	body = g7aTraceID.ReplaceAllString(body, `"$1":"<trace>"`)
	body = g7aRedirectParam.ReplaceAllString(body, "$1=<minted>")
	return normalizeG4(body)
}

// normalizeG7aLocation masks the per-request AuthnRequest and RelayState of
// an IdP redirect; a same-origin ACS redirect stays as it is.
func normalizeG7aLocation(v string) string {
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		return v
	}
	q := u.Query()
	for _, k := range []string{"SAMLRequest", "RelayState", "Signature", "SigAlg"} {
		if q.Has(k) {
			q.Set(k, "<minted>")
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// redactG7a masks every secret-bearing value so a failure message never
// prints one (G6/G7 ruling section 7).
func redactG7a(s string) string {
	s = g7aSecret.ReplaceAllString(s, `"$1":"<redacted>"`)
	s = g7aRedirectParam.ReplaceAllString(s, "$1=<redacted>")
	return g4CookieVal.ReplaceAllString(s, "$1=<redacted>")
}

// g7aDo runs one case and returns its comparable answer with the audit
// rows it appended on owner, which it then deletes.
func g7aDo(t *testing.T, h http.Handler, owner *sql.DB, c g7aCase) g2Answer {
	t.Helper()
	return g7aAnswer(t, g7aRaw(h, c), owner)
}

// g7aAnswer is the comparable form of rec.
func g7aAnswer(t *testing.T, rec *httptest.ResponseRecorder, owner *sql.DB) g2Answer {
	t.Helper()
	a := g2Answer{status: rec.Code, headers: map[string][]string{}, body: normalizeG7a(rec.Body.String())}
	for _, k := range g7aHeaders {
		if v := rec.Header().Values(k); len(v) > 0 {
			out := make([]string, len(v))
			for i, s := range v {
				if k == "Location" {
					out[i] = normalizeG7aLocation(s)
				} else {
					out[i] = normalizeG4Cookie(s)
				}
			}
			a.headers[k] = out
		}
	}
	a.audit = g3AppendedAudit(t, owner)
	return a
}

// diffG7a is diffG2 with every secret redacted.
func diffG7a(got, want g2Answer) string {
	d := diffG2(got, want)
	if d == "" {
		return ""
	}
	return redactG7a(d)
}

// g7aStart runs one login start on h (with query) and returns the raw
// answer and, when it is the IdP redirect, what the IdP learns from it.
func g7aStart(t *testing.T, h http.Handler, query string) (*httptest.ResponseRecorder, *g7aLoginRedirect) {
	t.Helper()
	rec := g7aRaw(h, g7aCase{method: http.MethodGet, path: g7aBase + "/login", query: query})
	if rec.Code != http.StatusFound {
		return rec, nil
	}
	login := parseG7aLogin(t, rec.Header().Get("Location"))
	return rec, &login
}

// g7aACS is the ACS case posting response under login's RelayState.
func g7aACS(login g7aLoginRedirect, response string, apply func(*http.Request)) g7aCase {
	return g7aCase{method: http.MethodPost, path: g7aBase + "/acs", form: acsForm(login.relayState, response), apply: apply}
}

// g7aState is a comparable digest of the three tables the SAML routes
// write, clock-free and free of the per-request hashes: one line per row,
// sorted. A session line carries its subject, scope, role and permission
// snapshot, and its absolute lifetime (the tenant's sign-in policy
// override, 86400s for t-active).
func g7aState(t *testing.T, owner *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	var lines []string
	for _, query := range []string{
		`SELECT concat_ws('|', 'authn', provider_config_id, status, COALESCE(return_to_path, ''), consumed_at IS NULL,
expires_at - issued_at) FROM identity_saml_authn_requests`,
		`SELECT concat_ws('|', 'replay', provider_config_id, status) FROM identity_saml_replay_keys`,
		`SELECT concat_ws('|', 'session', tenant_id, workspace_id, policy_revision_hash, subject_class, subject_id_hash, all_scopes,
permission_catalog_enforced, role_ids, allowed_permission_features, allowed_permission_data_classes, revoked_at IS NOT NULL,
absolute_expires_at - issued_at, idle_expires_at - issued_at)
FROM browser_sessions WHERE subject_class <> 'local_user'`,
	} {
		lines = append(lines, g6bRows(t, ctx, owner, query)...)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// g7aCount returns one integer the owner reads.
func g7aCount(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	return g4Scalar(t, db, query, args...)
}
