// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestFixture_AuthG6aReadYourWrites pins read-your-writes across replicas
// and pools: every G6a write committed on one dest replica's admin_write
// pool is what the next request on a second replica (its own pools on the
// same database) sees. A grant answers changed=true on A and changed=false
// on B; a revoke on B then answers changed=true and A's repeat
// changed=false; an invitation revoked on A is a no-op on B; a mapping
// created on A is deleted by its returned ref on B; and a policy PATCH on
// A is the stored row B's next PATCH merges onto.
func TestFixture_AuthG6aReadYourWrites(t *testing.T) {
	core, calls := failingCore(t)
	f := newG6aFixture(t)
	a, _, _ := g6aDest(t, core.URL, g6aFixtureEnv(t, f))
	b, _, _ := g6aDest(t, core.URL, g6aFixtureEnv(t, f))
	admin := g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)}
	grant := "/api/v0/auth/admin/role-assignments"
	steps := []struct {
		h          http.Handler
		method     string
		path, body string
		want       string
	}{
		{a, http.MethodPost, grant, g6aGrantBody(g6aRaceUser, g6aRaceRole), `"changed":true`},
		{b, http.MethodPost, grant, g6aGrantBody(g6aRaceUser, g6aRaceRole), `"changed":false`},
		{b, http.MethodPost, grant + "/revoke", g6aGrantBody(g6aRaceUser, g6aRaceRole), `"changed":true`},
		{a, http.MethodPost, grant + "/revoke", g6aGrantBody(g6aRaceUser, g6aRaceRole), `"changed":false`},
		{a, http.MethodPost, "/api/v0/auth/local/invitations/" + g6aInviteRace + "/revoke", "", `"revoked":true`},
		{b, http.MethodPost, "/api/v0/auth/local/invitations/" + g6aInviteRace + "/revoke", "", `"revoked":false`},
		{a, http.MethodPost, "/api/v0/auth/admin/idp-group-mappings", g6aMappingBody("pc-act", "g6a-ryw-group", g6aRaceRole), `"created":true`},
		{b, http.MethodDelete, "/api/v0/auth/admin/idp-group-mappings/" +
			g6aMappingRef("pc-act", "t-active", "w-1", g6aRaceRole, g2Hash("g6a-ryw-group")), "", `"deleted":true`},
		{a, http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", `{"idle_timeout_seconds":7200}`, `"idle_timeout_seconds":7200`},
		// B merges onto A's committed idle (7200): an absolute below it
		// is the merged-under-lock inversion.
		{b, http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", `{"absolute_timeout_seconds":3600}`, "invalid sign-in policy request"},
	}
	for i, s := range steps {
		rec := g4Raw(s.h, g6aCase(s.method, s.path, s.body, admin))
		if !strings.Contains(rec.Body.String(), s.want) {
			t.Fatalf("step %d %s %s = %d, body lacks %s", i, s.method, s.path, rec.Code, s.want)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG6aRequireSSORevokesLocalSessions pins the require_sso
// flip (G6/G7 ruling section 6): with a passing provider and an SSO admin
// proof seeded for t-active, the PATCH that sets require_sso=true answers
// 200 on the dest exactly as on the reference, and in the same transaction
// revokes every t-active local_user browser session with the policy row's
// own updated_at, leaving the break-glass and external OIDC sessions and
// every other tenant's sessions untouched. The admin cookie that made the
// change is then refused by the chain on the session pool (read-your-
// writes). The table state equals the reference after the flip.
func TestFixture_AuthG6aRequireSSORevokesLocalSessions(t *testing.T) {
	core, calls := failingCore(t)
	p := newG6aPair(t, core.URL)
	past := time.Now().UTC().Add(-time.Hour)
	future := time.Now().UTC().Add(time.Hour)
	for _, f := range []*g6aFixture{p.dest, p.ref} {
		mustExec(t, f.owner, `UPDATE identity_sign_in_policies SET sso_admin_verified_at = $1, sso_admin_verified_provider_config_id = 'pc-act'
WHERE tenant_id = 't-active'`, past)
		for _, class := range []string{"break_glass", "external_oidc_user"} {
			mustExec(t, f.owner, `INSERT INTO browser_sessions (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash,
subject_class, policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_permission_features, issued_at,
last_seen_at, idle_expires_at, absolute_expires_at, created_at, updated_at)
VALUES ($1, $2, 't-active', 'w-1', $3, $4, 'sha256:5eed0e1a', '[]', false, true, '[]', $5, $5, $6, $6, $5, $5)`,
				g2Hash("g6a-sess-"+class), g2Hash("csrf-g6a-sess-"+class), g2Hash("subject-u1"), class, past, future)
		}
	}
	activeLocal := func(f *g6aFixture) int {
		return g4Scalar(t, f.owner, `SELECT count(*) FROM browser_sessions WHERE tenant_id = 't-active' AND subject_class = 'local_user'
AND revoked_at IS NULL`)
	}
	toRevoke := activeLocal(p.dest)
	if toRevoke == 0 || activeLocal(p.ref) != toRevoke {
		t.Fatal("seed has no active t-active local_user session to revoke, or the two sides differ")
	}
	untouched := `SELECT count(*) FROM browser_sessions WHERE revoked_at IS NULL AND (tenant_id <> 't-active' OR subject_class <> 'local_user')`
	beforeOthers := g4Scalar(t, p.dest.owner, untouched)
	flip := g6aCase(http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", `{"require_sso":true}`,
		g4Case{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)})
	want := g6aDo(t, p.refH, p.ref.owner, flip)
	got := g6aDo(t, p.destH, p.dest.owner, flip)
	if d := diffG2(got, want); d != "" {
		t.Fatalf("require_sso flip: %s", d)
	}
	if got.status != http.StatusOK || !strings.Contains(got.body, `"require_sso":true`) {
		t.Fatalf("require_sso flip = %d, want 200 with require_sso true", got.status)
	}
	if d := g5bStateDiff(g6aState(t, p.dest.owner), g6aState(t, p.ref.owner)); d != "" {
		t.Fatalf("require_sso flip: table state differs: %s", d)
	}
	for side, f := range map[string]*g6aFixture{"dest": p.dest, "reference": p.ref} {
		if n := activeLocal(f); n != 0 {
			t.Errorf("%s: %d t-active local_user sessions still active after require_sso, want 0", side, n)
		}
		if n := g4Scalar(t, f.owner, `SELECT count(*) FROM browser_sessions s JOIN identity_sign_in_policies p ON p.tenant_id = s.tenant_id
WHERE s.tenant_id = 't-active' AND s.subject_class = 'local_user' AND s.revoked_at = p.updated_at AND s.updated_at = p.updated_at`); n != toRevoke {
			t.Errorf("%s: %d sessions carry the policy write's own timestamp, want all %d it revoked", side, n, toRevoke)
		}
		if n := g4Scalar(t, f.owner, untouched); n != beforeOthers {
			t.Errorf("%s: %d sessions outside t-active local_user remain active, want %d untouched", side, n, beforeOthers)
		}
	}
	after := g6aDo(t, p.destH, p.dest.owner, g6aCase(http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", `{"require_sso":false}`,
		g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)}))
	if after.status != http.StatusUnauthorized {
		t.Errorf("the revoked admin cookie's next request = %d, want the chain 401", after.status)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
