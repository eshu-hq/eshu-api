// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// g4CookieSSO is the browser session of an OIDC subject with no durable
// identity row: the self-service token routes provision it (core #12783).
const g4CookieSSO = "g4-cookie-sso-oidc"

// g4SSOUserID matches a user_id the store minted for the provisioned
// subject; the seeded u-1 stays as it is.
var g4SSOUserID = regexp.MustCompile(`"user_id":"([^"]+)"`)

// seedG4SSOSession adds an all-scopes external_oidc_user session in
// t-active/w-1 whose subject has no identity_users row, carrying the
// seeded active role r-reader. The external_auth_* columns are set and
// fresh: an OIDC session without them is revoked as stale on resolve.
func seedG4SSOSession(t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	mustExec(t, db, `INSERT INTO browser_sessions (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash,
subject_class, policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_permission_features,
external_provider_config_id, external_subject_id_hash, external_auth_validated_at, external_auth_stale_after,
external_group_hashes, issued_at, last_seen_at, idle_expires_at, absolute_expires_at, created_at, updated_at)
VALUES ($1, $2, 't-active', 'w-1', $3, 'external_oidc_user', 'sha256:5eed0e1a', '["r-reader"]', true, false, '[]',
'pc-act', $7, $4, $5, $8, $4, $4, $5, $6, $4, $4)`,
		g2Hash(g4CookieSSO), g2Hash("csrf-"+g4CookieSSO), g2Hash("subject-g4-sso"), past, future, future.Add(24*time.Hour),
		g2Hash("external-g4-sso"), `["`+g2Hash("group-g4-sso")+`"]`)
}

// g4SSOState digests what provisioning writes, identity-free: the
// provisioned subject's user, membership, and role rows, and every token
// row, with the minted user_id replaced by a placeholder.
func g4SSOState(t *testing.T, owner *sql.DB) string {
	t.Helper()
	var lines []string
	rows, err := owner.Query(`SELECT concat_ws('|', 'user', status, profile_handle_hash IS NOT NULL)
FROM identity_users WHERE subject_id_hash = $1
UNION ALL
SELECT concat_ws('|', 'membership', m.tenant_id, m.workspace_id, m.status, m.membership_source, m.policy_revision_hash)
FROM identity_tenant_memberships m JOIN identity_users u USING (user_id) WHERE u.subject_id_hash = $1
UNION ALL
SELECT concat_ws('|', 'role', r.tenant_id, r.workspace_id, r.role_id, r.assignment_source, r.status, r.policy_revision_hash)
FROM identity_membership_roles r JOIN identity_users u USING (user_id) WHERE u.subject_id_hash = $1
UNION ALL
SELECT concat_ws('|', 'token', CASE WHEN token_id LIKE 'tok-%' THEN token_id ELSE '<minted>' END, token_class, tenant_id,
workspace_id, CASE WHEN user_id LIKE 'u-%' THEN user_id ELSE '<provisioned>' END, status, COALESCE(display_label, ''))
FROM identity_token_metadata`, g2Hash("subject-g4-sso"))
	if err != nil {
		t.Fatalf("sso state query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("sso state scan: %v", err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("sso state rows: %v", err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// TestFixture_AuthG4ExternalSSOTokenProvision pins core #12783 on the
// session_write role: an OIDC browser session whose subject has no
// durable identity creates its own personal token twice (first create
// provisions the user, membership, and role rows; the second reuses them
// through the upsert paths), on the dest boot and the owner-backed
// reference, each on its own identically seeded database. Both answers
// must match (status, headers, normalized body, audit rows), the dest
// must answer 2xx, and the provisioned rows and token rows must match.
// A session_write role missing any provisioning grant answers 500 here
// while the reference answers 2xx.
func TestFixture_AuthG4ExternalSSOTokenProvision(t *testing.T) {
	core, calls := failingCore(t)
	p := newG4Pair(t, core.URL)
	seedG4SSOSession(t, p.dest.owner)
	seedG4SSOSession(t, p.ref.owner)
	for _, label := range []string{"g4-sso-first", "g4-sso-again"} {
		c := g4Case{
			name: "sso create " + label, method: http.MethodPost, path: "/api/v0/auth/local/api-tokens",
			body: `{"token_class":"personal","tenant_id":"t-active","workspace_id":"w-1","display_label":"` +
				label + `","expires_at":"` + g4Future + `"}`,
			apply: csrfCookie(g4CookieSSO, "csrf-"+g4CookieSSO),
		}
		want := g4Do(t, p.refH, p.ref.owner, c)
		got := g4Do(t, p.destH, p.dest.owner, c)
		want.body = g4SSOUserID.ReplaceAllString(want.body, `"user_id":"<provisioned>"`)
		got.body = g4SSOUserID.ReplaceAllString(got.body, `"user_id":"<provisioned>"`)
		if d := diffG2(got, want); d != "" {
			t.Errorf("%s: %s", c.name, d)
		}
		if got.status < 200 || got.status >= 300 {
			t.Errorf("%s: dest answered %d, want 2xx (provisioning must succeed on session_write)", c.name, got.status)
		}
		if g, w := g4SSOState(t, p.dest.owner), g4SSOState(t, p.ref.owner); g != w {
			t.Fatalf("%s: dest state\n%s\nreference state\n%s", c.name, g, w)
		}
	}
	if !strings.Contains(g4SSOState(t, p.dest.owner), "membership|t-active|w-1|active") {
		t.Fatalf("dest provisioned no active membership for the SSO subject:\n%s", g4SSOState(t, p.dest.owner))
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the SSO token creates, want 0", n)
	}
}
