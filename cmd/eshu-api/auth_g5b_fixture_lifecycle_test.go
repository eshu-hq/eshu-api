// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestFixture_AuthG5bReadYourWrites pins read-your-writes across the
// pools of one dest boot (every auth library pool is primary-pinned):
//
//   - an invitation created on identity_write is accepted by the very next
//     request, and the user that accept created is disabled by the next;
//   - the session the setup wizard mints on identity_write resolves on the
//     chain's session pool at once (an all-scopes write with it lands);
//   - disabling the wizard's owner on identity_write revokes that session,
//     and the very next request with it answers what the chain answers for
//     the seeded revoked session, never 204.
func TestFixture_AuthG5bReadYourWrites(t *testing.T) {
	_, calls := failingCore(t)
	f := newG5bFixture(t, testDEK(t))
	dest, _, _ := g5bDest(t, g5bFixtureEnv(t, f))
	shared := g4Case{apply: bearer(g2FixtureKey)}
	none := g4Case{apply: func(*http.Request) {}}

	created := g4Raw(dest, g5bCase("/api/v0/auth/local/invitations", `{"tenant_id":"t-active","workspace_id":"w-1",`+
		`"invite_code":"g5b-ryw-invite","invitee_handle":"g5b-ryw-invitee","role_id":"r-reader","expires_at":"`+g5bFuture+`"}`, shared))
	if created.Code != http.StatusCreated {
		t.Fatalf("invitation create = %d, want 201", created.Code)
	}
	accepted := g4Raw(dest, g5bCase("/api/v0/auth/local/invitations/accept", `{"invite_code":"g5b-ryw-invite",`+
		`"login_id":"g5b-ryw-acceptor","password":"g5b-ryw-password-1"}`, none))
	var acceptBody struct {
		UserID string `json:"user_id"`
	}
	if err := json.Unmarshal(accepted.Body.Bytes(), &acceptBody); err != nil || accepted.Code != http.StatusCreated || acceptBody.UserID == "" {
		t.Fatalf("accept right after create = %d (decode err %v), want 201 with a user id", accepted.Code, err)
	}
	if rec := g4Raw(dest, g5bCase("/api/v0/auth/local/users/"+acceptBody.UserID+"/disable", `{}`, shared)); rec.Code != http.StatusNoContent {
		t.Fatalf("disable of the user the accept just created = %d, want 204", rec.Code)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM identity_users WHERE user_id = $1 AND status = 'disabled'`, acceptBody.UserID); n != 1 {
		t.Fatalf("the accepted user is not disabled after the 204")
	}

	for _, step := range []struct{ path, body string }{
		{"/api/v0/auth/setup/claim", g5bSetupBody(g5bSetupPassword)},
		{"/api/v0/auth/setup/admin", g5bSetupAdminBody(g5bSetupPassword)},
	} {
		if rec := g4Raw(dest, g5bCase(step.path, step.body, none)); rec.Code != http.StatusOK {
			t.Fatalf("POST %s = %d, want 200", step.path, rec.Code)
		}
	}
	wizard := g5bSetupMFA(t, g4Raw(dest, g5bCase("/api/v0/auth/setup/mfa", g5bSetupBody(g5bSetupPassword), none)))
	reset := func(apply func(*http.Request)) int {
		return g4Raw(dest, g5bCase("/api/v0/auth/local/users/"+g5bTarget+"/mfa-reset", `{"recovery_codes":["g5b-ryw-rc"]}`,
			g4Case{apply: apply})).Code
	}
	if code := reset(withCookie(wizard.session, wizard.csrf)); code != http.StatusNoContent {
		t.Fatalf("an all-scopes write with the session minted on identity_write = %d, want 204", code)
	}
	if rec := g4Raw(dest, g5bCase("/api/v0/auth/local/users/"+g5bSetupOwner+"/disable", `{}`, shared)); rec.Code != http.StatusNoContent {
		t.Fatalf("disable of the wizard owner = %d, want 204", rec.Code)
	}
	revoked := reset(csrfCookie(g2CookieRevoked, "csrf-"+g2CookieRevoked))
	if code := reset(withCookie(wizard.session, wizard.csrf)); code == http.StatusNoContent || code != revoked {
		t.Fatalf("the disabled owner's session = %d right after the disable, want %d (the seeded revoked session's answer)", code, revoked)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
