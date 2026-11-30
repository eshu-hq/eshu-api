// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"testing"
)

// g5bLeg runs one case on the reference and then on the dest of p, fails
// on any status, header, body, audit, or table-state difference (redacted),
// and returns the dest answer.
func g5bLeg(t *testing.T, p *g5bPair, name string, c g4Case) g2Answer {
	t.Helper()
	want := g5bDo(t, p.refH, p.ref.owner, c)
	got := g5bDo(t, p.destH, p.dest.owner, c)
	if d := diffG5b(got, want); d != "" {
		t.Errorf("%s: %s", name, d)
	}
	if d := g5bStateDiff(g5bState(t, p.dest.owner), g5bState(t, p.ref.owner)); d != "" {
		t.Fatalf("%s: table state differs: %s", name, d)
	}
	return got
}

// g5bPolicyLegs drives the sign-in policy gates of the invitation pair
// against g5bPolicyTenant (local user creation forbidden, MFA required for
// all users) on both sides, and pins each dest answer:
//
//   - invitation create answers 403. The gate fails OPEN on a policy read
//     error, so a role without SELECT on identity_sign_in_policies would
//     answer 201 here while the reference answers 403;
//   - accept without recovery codes answers 400 (MFA required by policy;
//     this gate fails closed, so it alone cannot show the grant);
//   - accept with recovery codes answers 201, which needs the policy read
//     to succeed inside the accept transaction.
func g5bPolicyLegs(t *testing.T, p *g5bPair) {
	t.Helper()
	shared := g4Case{name: "shared_key", apply: bearer(g2FixtureKey)}
	for _, leg := range []struct {
		name, path, body string
		want             int
	}{
		{
			"policy: invitation create in a tenant that forbids local users", "/api/v0/auth/local/invitations",
			`{"tenant_id":"` + g5bPolicyTenant + `","workspace_id":"w-1","invite_code":"g5b-invite-policy-new",` +
				`"invitee_handle":"g5b-policy-invitee","role_id":"r-g5b-policy","expires_at":"` + g5bFuture + `"}`, http.StatusForbidden,
		},
		{
			"policy: accept without MFA where the policy requires it", "/api/v0/auth/local/invitations/accept",
			`{"invite_code":"` + g5bInvitePolicy + `","login_id":"g5b-policy-acceptor","password":"g5b-policy-password-1"}`, http.StatusBadRequest,
		},
		{
			"policy: accept with recovery codes where the policy requires MFA", "/api/v0/auth/local/invitations/accept",
			`{"invite_code":"` + g5bInvitePolicy + `","login_id":"g5b-policy-acceptor","password":"g5b-policy-password-1",` +
				`"recovery_codes":["g5b-policy-rc"]}`, http.StatusCreated,
		},
	} {
		if got := g5bLeg(t, p, leg.name, g5bCase(leg.path, leg.body, shared)); got.status != leg.want {
			t.Errorf("%s: dest answered %d, want %d", leg.name, got.status, leg.want)
		}
	}
}
