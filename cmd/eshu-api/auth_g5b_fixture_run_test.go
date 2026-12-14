// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// g5bRoute is one G5b route spelling with the body its request sends.
type g5bRoute struct {
	path, body string
	// slash reports whether the route's loop registers the slash twin on
	// the seamed handler (every route but the invitation pair).
	slash bool
}

// g5bFuture is a fixed expiry for request bodies, so both sides answer the
// same expires_at.
var g5bFuture = time.Now().UTC().Add(72 * time.Hour).Truncate(time.Second).Format(time.RFC3339)

// g5bSetupBody is a setup claim/mfa body proving the sealed credential.
func g5bSetupBody(password string) string {
	return `{"username":"` + g5bSetupUser + `","password":"` + password + `"}`
}

// g5bSetupDeferredBody is a setup MFA body that defers the wizard seal to
// the authenticated step 4 (core #12776 defer_seal).
func g5bSetupDeferredBody(password string) string {
	return `{"username":"` + g5bSetupUser + `","password":"` + password + `","defer_seal":true}`
}

// g5bSetupAdminBody is a setup admin body proving the sealed credential
// and supplying the replacement administrator password.
func g5bSetupAdminBody(password string) string {
	return `{"username":"` + g5bSetupUser + `","password":"` + password + `","new_password":"` + g5bSetupNewPassword + `"}`
}

// g5bRoutes are the eleven routes in an order that leaves each success leg
// reachable: the bootstrap first (it needs an instance with no local
// credential), the lifecycle routes on the target user, the disable last
// of those, then the setup wizard. Its MFA step defers the seal
// (defer_seal, core #12776), so step 3 consumes the bootstrap envelope
// while setup stays open, and the authenticated step 4
// (POST /api/v0/auth/setup/complete, an all-scope seal) answers 2xx and
// seals the wizard. The undeferred MFA seal is pinned by
// TestFixture_AuthG5bSetupWizardEndToEnd.
func g5bRoutes() []g5bRoute {
	return []g5bRoute{
		{"/api/v0/auth/local/bootstrap", `{"tenant_id":"t-g5b","workspace_id":"w-1","login_id":"g5b-boot","profile_handle":"g5b-boot",` +
			`"password":"g5b-boot-password-1","recovery_codes":["g5b-boot-rc"]}`, true},
		{"/api/v0/auth/local/break-glass", `{"tenant_id":"t-active","workspace_id":"w-1","subject_id":"subject-u1",` +
			`"break_glass_code":"g5b-bg-diff","expires_at":"` + g5bFuture + `"}`, true},
		{"/api/v0/auth/local/invitations", `{"tenant_id":"t-active","workspace_id":"w-1","invite_code":"g5b-invite-created",` +
			`"invitee_handle":"g5b-invitee","role_id":"r-reader","expires_at":"` + g5bFuture + `"}`, false},
		{"/api/v0/auth/local/invitations/accept", `{"invite_code":"` + g5bInviteDiff + `","login_id":"g5b-acceptor",` +
			`"profile_handle":"g5b-acceptor","password":"g5b-accept-password-1"}`, false},
		{"/api/v0/auth/local/users/" + g5bTarget + "/password", `{"password":"g5b-reset-password-1"}`, true},
		{"/api/v0/auth/local/users/" + g5bTarget + "/mfa-reset", `{"recovery_codes":["g5b-reset-rc"]}`, true},
		{"/api/v0/auth/local/users/" + g5bTarget + "/disable", `{}`, true},
		{"/api/v0/auth/setup/claim", g5bSetupBody(g5bSetupPassword), true},
		{"/api/v0/auth/setup/admin", g5bSetupAdminBody(g5bSetupPassword), true},
		{"/api/v0/auth/setup/mfa", g5bSetupDeferredBody(g5bSetupPassword), true},
		{"/api/v0/auth/setup/complete", `{}`, true},
	}
}

// g5bCase builds the POST case of one route spelling and credential.
func g5bCase(path, body string, c g4Case) g4Case {
	c.method, c.path, c.body = http.MethodPost, path, body
	return c
}

var (
	g5bMintedID = regexp.MustCompile(`"(user_id|invite_id|recovery_id)":"([^"]+)"`)
	g5bCodes    = regexp.MustCompile(`"recovery_codes":\[[^\]]*\]`)
	g5bSecretKV = regexp.MustCompile(`"(invite_code|break_glass_code|csrf_token|api_token|password|new_password)":"[^"]*"`)
)

// normalizeG5b replaces what each side mints on its own (user, invite and
// recovery ids, setup recovery codes, the session and CSRF secrets, and
// wall-clock times) with placeholders; seeded ids and every other byte
// stay.
func normalizeG5b(body string) string {
	body = g5bMintedID.ReplaceAllStringFunc(body, func(m string) string {
		parts := g5bMintedID.FindStringSubmatch(m)
		if strings.HasPrefix(parts[2], "u-") {
			return m
		}
		return `"` + parts[1] + `":"<minted>"`
	})
	body = g5bCodes.ReplaceAllString(body, `"recovery_codes":"<codes>"`)
	return normalizeG4(body)
}

// redactG5b masks every secret-bearing value (fixture constants included)
// so a failure message never prints one (G5 ruling section 7).
func redactG5b(s string) string {
	s = g5bSecretKV.ReplaceAllString(s, `"$1":"<redacted>"`)
	return g5bCodes.ReplaceAllString(s, `"recovery_codes":"<redacted>"`)
}

// g5bDo runs one case like g4Do with the G5b normalization.
func g5bDo(t *testing.T, h http.Handler, owner *sql.DB, c g4Case) g2Answer {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, c.request())
	return g5bAnswerOf(t, rec, owner)
}

// g5bAnswerOf is the normalized answer of a recorded response plus the
// audit rows it appended, for the legs that also read the raw secrets.
func g5bAnswerOf(t *testing.T, rec *httptest.ResponseRecorder, owner *sql.DB) g2Answer {
	t.Helper()
	a := g2Answer{status: rec.Code, headers: map[string][]string{}, body: normalizeG5b(rec.Body.String())}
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

// diffG5b is diffG2 with every body and header redacted.
func diffG5b(got, want g2Answer) string {
	d := diffG2(got, want)
	if d == "" {
		return ""
	}
	return redactG5b(d)
}

// g5bState is a comparable digest of the tables the G5b routes write,
// identity-free and clock-free: one line per row (or per count), sorted.
func g5bState(t *testing.T, owner *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	var lines []string
	for _, query := range []string{
		`SELECT concat_ws('|', 'tenant', tenant_id, status, tombstoned_at IS NULL) FROM tenants`,
		`SELECT concat_ws('|', 'workspace', tenant_id, workspace_id, status) FROM workspaces`,
		`SELECT concat_ws('|', 'user', subject_id_hash, status, disabled_at IS NOT NULL) FROM identity_users`,
		`SELECT concat_ws('|', 'credentials', u.subject_id_hash, c.status, count(*)) FROM identity_local_credentials c
JOIN identity_users u ON u.user_id = c.user_id GROUP BY u.subject_id_hash, c.status`,
		`SELECT concat_ws('|', 'factors', u.subject_id_hash, f.factor_kind, f.status, count(*)) FROM identity_mfa_factors f
JOIN identity_users u ON u.user_id = f.user_id GROUP BY u.subject_id_hash, f.factor_kind, f.status`,
		`SELECT concat_ws('|', 'codes', u.subject_id_hash, r.status, count(*)) FROM identity_mfa_recovery_codes r
JOIN identity_users u ON u.user_id = r.user_id GROUP BY u.subject_id_hash, r.status`,
		`SELECT concat_ws('|', 'membership', m.tenant_id, m.workspace_id, u.subject_id_hash, m.status) FROM identity_tenant_memberships m
JOIN identity_users u ON u.user_id = m.user_id`,
		`SELECT concat_ws('|', 'member_role', m.tenant_id, m.workspace_id, u.subject_id_hash, m.role_id, m.status) FROM identity_membership_roles m
JOIN identity_users u ON u.user_id = m.user_id`,
		`SELECT concat_ws('|', 'role', tenant_id, role_id, status) FROM identity_roles`,
		`SELECT concat_ws('|', 'invitation', tenant_id, workspace_id, invite_code_hash, role_id, status, accepted_at IS NOT NULL)
FROM identity_invitations`,
		`SELECT concat_ws('|', 'break_glass', tenant_id, workspace_id, subject_id_hash, break_glass_code_hash, status, reason_code)
FROM identity_break_glass_windows`,
		`SELECT concat_ws('|', 'envelope', tenant_id, workspace_id, subject_id_hash, consumed_at IS NOT NULL, sealed_credential = '')
FROM identity_bootstrap_credentials`,
		`SELECT concat_ws('|', 'sessions', tenant_id, workspace_id, subject_class, all_scopes, revoked_at IS NOT NULL, count(*))
FROM browser_sessions GROUP BY tenant_id, workspace_id, subject_class, all_scopes, revoked_at IS NOT NULL`,
		`SELECT concat_ws('|', 'attempts', count(*)) FROM identity_local_auth_attempts`,
	} {
		lines = append(lines, g5bRows(t, ctx, owner, query)...)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// g5bRows returns the single text column of every row query returns.
func g5bRows(t *testing.T, ctx context.Context, db *sql.DB, query string) []string {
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

// g5bStateDiff names the first differing state line, never a value beyond
// the identity-free digest.
func g5bStateDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return fmt.Sprintf("line %d: dest %q, reference %q", i, gl, wl)
		}
	}
	return ""
}
