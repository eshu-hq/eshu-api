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
)

// g6bRoute is one G6b route with the body its request sends.
type g6bRoute struct {
	path, body string
}

// g6bOIDCBody is an OIDC create or update body. The client_secret is a
// fixture value; it is sealed by the library and never printed.
func g6bOIDCBody(id, clientID, secret string) string {
	idField := ""
	if id != "" {
		idField = `"provider_config_id":"` + id + `",`
	}
	return `{` + idField + `"provider_kind":"oidc","issuer":"` + g6bIssuer + `","client_id":"` + clientID +
		`","client_secret":"` + secret + `","scopes":["openid","email"],"redirect_url":"https://eshu.g6b.invalid/cb"}`
}

// g6bSAMLBody is a SAML create body carrying SP signing material (opaque
// fixture strings: create seals them without parsing).
func g6bSAMLBody(id string) string {
	return `{"provider_config_id":"` + id + `","provider_kind":"saml","entity_id":"https://idp.g6b.invalid/saml",` +
		`"metadata_url":"https://idp.g6b.invalid/saml/metadata","sp_private_key":"g6b-sp-private-key-diff",` +
		`"sp_certificate":"g6b-sp-certificate-diff"}`
}

// g6bRevertBody targets one revision.
func g6bRevertBody(rev string) string { return `{"revision_id":"` + rev + `"}` }

// g6bRoutes are the four routes, in an order that leaves each success leg
// reachable: two creates (OIDC and SAML), then update, revert, and disable
// on g6bSeed.
func g6bRoutes() []g6bRoute {
	return []g6bRoute{
		{"/api/v0/auth/admin/provider-configs", g6bOIDCBody("pc-g6b-new", "cid-g6b-new", "g6b-client-secret-diff")},
		{"/api/v0/auth/admin/provider-configs", g6bSAMLBody("pc-g6b-saml")},
		{"/api/v0/auth/admin/provider-configs/" + g6bSeed, g6bOIDCBody("", "cid-g6b-seed", "g6b-client-secret-upd")},
		{"/api/v0/auth/admin/provider-configs/" + g6bSeed + "/revert", g6bRevertBody(g6bSeedRev0)},
		{"/api/v0/auth/admin/provider-configs/" + g6bSeed + "/disable", `{}`},
	}
}

// g6bEdgeCase is one cookie-admin probe beyond the credential matrix,
// with the status it must answer on both sides.
type g6bEdgeCase struct {
	name   string
	c      g4Case
	status int
}

// g6bEdgeCases are the library's own refusals and the recorded finding:
// cross-tenant targets (404 both ways), a create and a duplicate create
// in each tenant (the identity key is per tenant: 409 in the same tenant,
// 200 in the other; the matrix's create of pc-g6b-new first succeeds for
// the t-xtn admin, which runs before cookie_admin, so the t-active admin's
// later create of that id is the primary-key conflict below), a kind
// mismatch (400, G3's seeded pc-act is kind "oidc"), a revert to an
// unknown revision (404), a revert to the active revision (200,
// changed=false), and a client-supplied provider_config_id that already
// exists under another identity key. Before coreserve v0.9.22 that INSERT
// hit the primary key outside the partial-index arbiter and the library
// answered 500; core #12774 dropped the inference target (ON CONFLICT DO
// NOTHING), so any unique violation is the duplicate-key path and the
// library answers 409 on both sides.
func g6bEdgeCases() []g6bEdgeCase {
	active := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	other := csrfCookie(g3CookieOther, "csrf-"+g3CookieOther)
	post := func(path, body string, apply func(*http.Request)) g4Case {
		return g4Case{method: http.MethodPost, path: "/api/v0/auth/admin/provider-configs" + path, body: body, apply: apply}
	}
	return []g6bEdgeCase{
		{"update_xtn_by_active", post("/pc-xtn", g6bOIDCBody("", "cid-x", "g6b-secret-x"), active), http.StatusNotFound},
		{"disable_active_by_xtn", post("/"+g6bSeed+"/disable", `{}`, other), http.StatusNotFound},
		{"revert_active_by_xtn", post("/"+g6bSeed+"/revert", g6bRevertBody(g6bSeedRev1), other), http.StatusNotFound},
		{"create_in_active", post("", g6bOIDCBody("pc-g6b-act", "cid-g6b-act", "g6b-secret-act"), active), http.StatusOK},
		{"duplicate_key_create", post("", g6bOIDCBody("pc-g6b-dup", "cid-g6b-act", "g6b-secret-dup"), active), http.StatusConflict},
		{"duplicate_key_create_xtn", post("", g6bOIDCBody("pc-g6b-dup-x", "cid-g6b-new", "g6b-secret-dupx"), other), http.StatusConflict},
		{"same_key_other_tenant", post("", g6bOIDCBody("pc-g6b-act-x", "cid-g6b-act", "g6b-secret-actx"), other), http.StatusOK},
		{"kind_mismatch_update", post("/pc-act", g6bOIDCBody("", "cid-k", "g6b-secret-k"), active), http.StatusBadRequest},
		{"revert_unknown_revision", post("/"+g6bSeed+"/revert", g6bRevertBody("rev-g6b-none"), active), http.StatusNotFound},
		{"revert_to_active_noop", post("/"+g6bSeed+"/revert", g6bRevertBody(g6bSeedRev0), active), http.StatusOK},
		{"existing_id_other_key_409", post("", g6bOIDCBody("pc-act", "cid-g6b-pk", "g6b-secret-pk"), active), http.StatusConflict},
		{"missing_secret", post("", `{"provider_kind":"oidc","issuer":"`+g6bIssuer+`","client_id":"cid-none"}`, active), http.StatusBadRequest},
	}
}

var (
	g6bMintedID = regexp.MustCompile(`"(provider_config_id|revision_id)":"(?:pc|rev)_[A-Za-z0-9_-]+"`)
	g6bSecretKV = regexp.MustCompile(`"(client_secret|sp_private_key|sp_certificate|csrf_token)":"[^"]*"`)
	g6bTraceID  = regexp.MustCompile(`"(trace_id|span_id)":"[0-9a-f]+"`)
)

// normalizeG6b replaces what each side mints on its own (generated
// provider config and revision ids, trace ids, and wall-clock times) with
// placeholders; seeded and client-supplied ids and every other byte stay.
func normalizeG6b(body string) string {
	body = g6bMintedID.ReplaceAllString(body, `"$1":"<minted>"`)
	body = g6bTraceID.ReplaceAllString(body, `"$1":"<trace>"`)
	return normalizeG4(body)
}

// redactG6b masks every secret-bearing value so a failure message never
// prints one (G6/G7 ruling section 7).
func redactG6b(s string) string {
	return g6bSecretKV.ReplaceAllString(s, `"$1":"<redacted>"`)
}

// g6bCase builds the POST case of one route and credential.
func g6bCase(path, body string, c g4Case) g4Case {
	c.method, c.path, c.body = http.MethodPost, path, body
	return c
}

// g6bDo runs one case like g4Do with the G6b normalization and returns the
// audit rows it appended on owner.
func g6bDo(t *testing.T, h http.Handler, owner *sql.DB, c g4Case) g2Answer {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, c.request())
	a := g2Answer{status: rec.Code, headers: map[string][]string{}, body: normalizeG6b(rec.Body.String())}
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

// diffG6b is diffG2 with every body redacted.
func diffG6b(got, want g2Answer) string {
	d := diffG2(got, want)
	if d == "" {
		return ""
	}
	return redactG6b(d)
}

// g6bState is a comparable digest of the two tables the G6b routes write,
// clock-free, with minted ids masked and the sealed secret reduced to its
// envelope shape: one line per row, sorted.
func g6bState(t *testing.T, owner *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	var lines []string
	for _, query := range []string{
		`SELECT concat_ws('|', 'config', CASE WHEN provider_config_id LIKE 'pc\_%' THEN '<minted>' ELSE provider_config_id END,
tenant_id, provider_kind, provider_key_hash, status, COALESCE(issuer_hash, ''), COALESCE(client_id_hash, ''),
COALESCE(entity_id_hash, ''), COALESCE(metadata_url_hash, ''),
CASE WHEN active_revision_id LIKE 'rev\_%' THEN '<minted>' ELSE COALESCE(active_revision_id, '') END, tombstoned_at IS NULL)
FROM identity_provider_configs`,
		`SELECT concat_ws('|', 'revision', provider_config_id, CASE WHEN revision_id LIKE 'rev\_%' THEN '<minted>' ELSE revision_id END,
status, configuration_hash, COALESCE(metadata_hash, ''), COALESCE(configuration, ''), sealed_secret LIKE 'ESK1.%',
superseded_at IS NULL, activated_at IS NULL) FROM identity_provider_config_revisions`,
	} {
		lines = append(lines, g6bRows(t, ctx, owner, query)...)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// g6bRows returns the single text column of every row query returns.
func g6bRows(t *testing.T, ctx context.Context, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		t.Fatalf("state query %.40q: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("state scan: %v", err)
		}
		out = append(out, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("state rows: %v", err)
	}
	return out
}
