// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// g6aRoute is one G6a route with the body its request sends. Every G6a
// registration site registers the slash twin on the seamed handler.
type g6aRoute struct {
	method, path, body string
}

// g6aGrantBody is the role-assignment grant and revoke body for user and
// role.
func g6aGrantBody(user, role string) string {
	return `{"user_id":"` + user + `","role_id":"` + role + `"}`
}

// g6aMappingBody is the IdP group mapping create body.
func g6aMappingBody(provider, group, role string) string {
	return `{"provider_config_id":"` + provider + `","external_group":"` + group + `","role_id":"` + role + `"}`
}

// g6aSeededRef is the mapping_ref of the seeded t-active group mapping
// (seedG3: pc-act, group-act, r-reader).
var g6aSeededRef = g6aMappingRef("pc-act", "t-active", "w-1", "r-reader", g2Hash("group-act"))

// g6aRoutes are the six routes in an order that keeps each success leg
// reachable: the invitation revoke, the grant, its revoke, the mapping
// create, the seeded mapping delete, then a timeout-only policy PATCH
// (never require_sso, which would revoke the admin cookie).
func g6aRoutes() []g6aRoute {
	return []g6aRoute{
		{http.MethodPost, "/api/v0/auth/local/invitations/inv-act/revoke", ""},
		{http.MethodPost, "/api/v0/auth/admin/role-assignments", g6aGrantBody(g6aMember, "r-reader")},
		{http.MethodPost, "/api/v0/auth/admin/role-assignments/revoke", g6aGrantBody(g6aMember, "r-reader")},
		{http.MethodPost, "/api/v0/auth/admin/idp-group-mappings", g6aMappingBody("pc-act", "g6a-diff-group", "r-reader")},
		{http.MethodDelete, "/api/v0/auth/admin/idp-group-mappings/" + g6aSeededRef, ""},
		{http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", `{"idle_timeout_seconds":1800,"absolute_timeout_seconds":43200}`},
	}
}

// g6aCase builds the case of one route spelling and credential.
func g6aCase(method, path, body string, c g4Case) g4Case {
	c.method, c.path, c.body = method, path, body
	return c
}

// g6aDenialCases are the success-shaped denials the matrix does not reach:
// unknown role, non-member, unknown provider, missing invitation,
// workspace mismatch, bad JSON, invalid and inverted timeouts, the
// require_sso guardrail (no SSO admin proof), a legacy mapping ref, and
// the cross-tenant probes on the other tenant's rows.
func g6aDenialCases() []g4Case {
	active := g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)}
	other := g4Case{apply: csrfCookie(g3CookieOther, "csrf-"+g3CookieOther)}
	grant := "/api/v0/auth/admin/role-assignments"
	mapping := "/api/v0/auth/admin/idp-group-mappings"
	policy := "/api/v0/auth/admin/sign-in-policy"
	named := func(name string, c g4Case) g4Case { c.name = name; return c }
	return []g4Case{
		named("grant_unknown_role", g6aCase(http.MethodPost, grant, g6aGrantBody(g6aMember, "r-missing"), active)),
		named("grant_non_member", g6aCase(http.MethodPost, grant, g6aGrantBody("u-missing", "r-reader"), active)),
		named("grant_missing_fields", g6aCase(http.MethodPost, grant, `{"user_id":""}`, active)),
		named("grant_bad_json", g6aCase(http.MethodPost, grant, `{"user_id":`, active)),
		named("grant_workspace_mismatch", g6aCase(http.MethodPost, grant, `{"user_id":"`+g6aMember+`","role_id":"r-reader","workspace_id":"w-2"}`, active)),
		named("revoke_absent", g6aCase(http.MethodPost, grant+"/revoke", g6aGrantBody(g6aMember, "r-missing"), active)),
		named("mapping_unknown_provider", g6aCase(http.MethodPost, mapping, g6aMappingBody("pc-missing", "g", "r-reader"), active)),
		named("mapping_unknown_role", g6aCase(http.MethodPost, mapping, g6aMappingBody("pc-act", "g", "r-missing"), active)),
		named("mapping_cross_tenant_provider", g6aCase(http.MethodPost, mapping, g6aMappingBody("pc-"+authG3OtherMarker, "g", "r-reader"), active)),
		named("mapping_delete_legacy_ref", g6aCase(http.MethodDelete, mapping+"/0123456789abcdef0123456789abcdef", "", active)),
		named("mapping_delete_absent", g6aCase(http.MethodDelete, mapping+"/"+strings.Repeat("ab", 32), "", active)),
		named("mapping_delete_cross_tenant", g6aCase(http.MethodDelete,
			mapping+"/"+g6aMappingRef("pc-"+authG3OtherMarker, "t-"+authG3OtherMarker, "w-1", "r-xtn-admin", g2Hash("group-"+authG3OtherMarker)), "", active)),
		named("invite_missing", g6aCase(http.MethodPost, "/api/v0/auth/local/invitations/inv-missing/revoke", "", active)),
		named("invite_cross_tenant", g6aCase(http.MethodPost, "/api/v0/auth/local/invitations/inv-"+authG3OtherMarker+"/revoke", "", active)),
		named("invite_cross_tenant_by_xtn", g6aCase(http.MethodPost, "/api/v0/auth/local/invitations/"+g6aInviteRace+"/revoke", "", other)),
		named("grant_cross_tenant_by_xtn", g6aCase(http.MethodPost, grant, g6aGrantBody(g6aMember, "r-reader"), other)),
		named("policy_bad_timeout", g6aCase(http.MethodPatch, policy, `{"idle_timeout_seconds":5}`, active)),
		named("policy_inverted_timeouts", g6aCase(http.MethodPatch, policy, `{"idle_timeout_seconds":7200,"absolute_timeout_seconds":3600}`, active)),
		named("policy_merged_inversion", g6aCase(http.MethodPatch, policy, `{"absolute_timeout_seconds":600}`, active)),
		named("policy_require_sso_guardrail", g6aCase(http.MethodPatch, policy, `{"require_sso":true}`, active)),
		named("policy_bad_json", g6aCase(http.MethodPatch, policy, `{"require_sso":`, active)),
	}
}

// g6aDo runs one case like g4Do (normalized body and cookies, the audit
// rows it appended on owner).
func g6aDo(t *testing.T, h http.Handler, owner *sql.DB, c g4Case) g2Answer {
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

// g6aState is a comparable digest of the tables the G6a routes write,
// clock-free: one line per row (or per count), sorted.
func g6aState(t *testing.T, owner *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	var lines []string
	for _, query := range []string{
		`SELECT concat_ws('|', 'invitation', invite_id, tenant_id, workspace_id, status, revoked_at IS NOT NULL, accepted_at IS NOT NULL)
FROM identity_invitations`,
		`SELECT concat_ws('|', 'member_role', tenant_id, workspace_id, user_id, role_id, status, assignment_source, policy_revision_hash,
tombstoned_at IS NULL) FROM identity_membership_roles`,
		`SELECT concat_ws('|', 'mapping', provider_config_id, external_group_hash, tenant_id, workspace_id, role_id, status, mapping_source,
policy_revision_hash, tombstoned_at IS NULL) FROM identity_provider_group_role_mappings`,
		`SELECT concat_ws('|', 'policy', tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users,
COALESCE(idle_timeout_seconds, 0), COALESCE(absolute_timeout_seconds, 0), policy_revision_hash) FROM identity_sign_in_policies`,
		`SELECT concat_ws('|', 'sessions', tenant_id, subject_class, revoked_at IS NOT NULL, count(*)) FROM browser_sessions
GROUP BY tenant_id, subject_class, revoked_at IS NOT NULL`,
		`SELECT concat_ws('|', 'users', count(*)) FROM identity_users`,
	} {
		lines = append(lines, g5bRows(t, ctx, owner, query)...)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}
