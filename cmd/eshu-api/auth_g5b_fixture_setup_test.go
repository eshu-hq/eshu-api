// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// g5bSetupOwner is the user the seeded bootstrap envelope belongs to.
const g5bSetupOwner = "u-g5b-admin"

// g5bSetupMFAAnswer is the part of a setup/mfa 200 the fixtures check:
// the recovery codes shown once, and the session cookie with its CSRF.
type g5bSetupMFAAnswer struct {
	codes   []string
	session *http.Cookie
	csrf    string
}

// g5bSetupMFA reads the one-time secrets of a setup/mfa 200. It never
// prints them: a failure names only the status and what is missing.
func g5bSetupMFA(t *testing.T, rec *httptest.ResponseRecorder) g5bSetupMFAAnswer {
	t.Helper()
	var body struct {
		Status        string   `json:"status"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || body.Status != "completed" ||
		len(body.RecoveryCodes) == 0 {
		t.Fatalf("setup/mfa = %d (decode err %v, %d recovery codes), want 200 completed with codes", rec.Code, err, len(body.RecoveryCodes))
	}
	session, csrf := g4SessionCookie(t, rec)
	return g5bSetupMFAAnswer{codes: body.RecoveryCodes, session: session, csrf: csrf}
}

// g5bWizardDone checks what a completed wizard left on one side: the
// envelope consumed and blanked, exactly one active credential for the
// owner whose bcrypt hash matches the new password (checked inside
// PostgreSQL with pgcrypto, so the hash never leaves the database), and
// every recovery code shown in the answer stored, active, for the owner.
func g5bWizardDone(t *testing.T, side string, owner *sql.DB, codes []string) {
	t.Helper()
	mustExec(t, owner, "CREATE EXTENSION IF NOT EXISTS pgcrypto")
	if n := g4Scalar(t, owner, `SELECT count(*) FROM identity_bootstrap_credentials
WHERE consumed_at IS NOT NULL AND sealed_credential = ''`); n != 1 {
		t.Errorf("%s: %d consumed and blanked envelopes, want 1", side, n)
	}
	if n := g4Scalar(t, owner, `SELECT count(*) FROM identity_local_credentials WHERE user_id = $1 AND status = 'active'
AND revoked_at IS NULL`, g5bSetupOwner); n != 1 {
		t.Errorf("%s: owner has %d active credentials, want 1", side, n)
	}
	if n := g4Scalar(t, owner, `SELECT count(*) FROM identity_local_credentials WHERE user_id = $1 AND status = 'active'
AND crypt($2, password_hash) = password_hash`, g5bSetupOwner, g5bSetupNewPassword); n != 1 {
		t.Errorf("%s: the owner's active credential does not verify the wizard's new password", side)
	}
	stored := 0
	for _, code := range codes {
		stored += g4Scalar(t, owner, `SELECT count(*) FROM identity_mfa_recovery_codes WHERE user_id = $1 AND status = 'active'
AND recovery_code_hash = $2`, g5bSetupOwner, g5bHash(code))
	}
	if stored != len(codes) {
		t.Errorf("%s: %d of the %d recovery codes the answer showed are stored active for the owner", side, stored, len(codes))
	}
	if n := g4Scalar(t, owner, `SELECT count(*) FROM identity_mfa_factors WHERE user_id = $1 AND status = 'active'`, g5bSetupOwner); n != 1 {
		t.Errorf("%s: owner has %d active MFA factors, want 1", side, n)
	}
}

// TestFixture_AuthG5bSetupWizardEndToEnd walks the first-run wizard on the
// dest boot (identity_write pool, the DEK from the pod environment) and on
// the owner-backed reference in the same order: a wrong bootstrap password
// (401), claim (200), a new password that is too short (400), admin (200),
// MFA (200 with recovery codes and a session), then every step again
// (410, sealed). Every step answers the same on both sides. The setup/mfa
// 200 passes its one-time secrets verbatim: each recovery code it showed
// is stored for the owner and the minted session cookie resolves on the
// chain (session pool) for an all-scopes write.
func TestFixture_AuthG5bSetupWizardEndToEnd(t *testing.T) {
	_, calls := failingCore(t)
	p := newG5bPair(t)
	none := g4Case{name: "no_credential", apply: func(*http.Request) {}}
	step := func(name, path, body string, want int) {
		t.Helper()
		if got := g5bLeg(t, p, name, g5bCase(path, body, none)); got.status != want {
			t.Errorf("%s: dest answered %d, want %d", name, got.status, want)
		}
	}
	step("claim, wrong bootstrap password", "/api/v0/auth/setup/claim", g5bSetupBody("g5b-not-the-password"), http.StatusUnauthorized)
	step("claim", "/api/v0/auth/setup/claim", g5bSetupBody(g5bSetupPassword), http.StatusOK)
	step("admin, new password too short", "/api/v0/auth/setup/admin",
		`{"username":"`+g5bSetupUser+`","password":"`+g5bSetupPassword+`","new_password":"short"}`, http.StatusBadRequest)
	step("admin", "/api/v0/auth/setup/admin", g5bSetupAdminBody(g5bSetupPassword), http.StatusOK)

	mfa := g5bCase("/api/v0/auth/setup/mfa", g5bSetupBody(g5bSetupPassword), none)
	refRec, destRec := g4Raw(p.refH, mfa), g4Raw(p.destH, mfa)
	if d := diffG5b(g5bAnswerOf(t, destRec, p.dest.owner), g5bAnswerOf(t, refRec, p.ref.owner)); d != "" {
		t.Errorf("mfa: %s", d)
	}
	if d := g5bStateDiff(g5bState(t, p.dest.owner), g5bState(t, p.ref.owner)); d != "" {
		t.Fatalf("mfa: table state differs: %s", d)
	}
	destMFA, refMFA := g5bSetupMFA(t, destRec), g5bSetupMFA(t, refRec)
	g5bWizardDone(t, "dest", p.dest.owner, destMFA.codes)
	g5bWizardDone(t, "reference", p.ref.owner, refMFA.codes)

	// The cookie minted on identity_write resolves on the session pool
	// at once (primary-pinned pools): an all-scopes write with it lands.
	// Each side uses its own minted session, so the tables stay equal.
	use := func(a g5bSetupMFAAnswer) g4Case {
		return g5bCase("/api/v0/auth/local/users/"+g5bTarget+"/mfa-reset", `{"recovery_codes":["g5b-wizard-rc"]}`,
			g4Case{apply: withCookie(a.session, a.csrf)})
	}
	if rec := g4Raw(p.refH, use(refMFA)); rec.Code != http.StatusNoContent {
		t.Errorf("reference: an all-scopes write with the wizard's session = %d, want 204", rec.Code)
	}
	if rec := g4Raw(p.destH, use(destMFA)); rec.Code != http.StatusNoContent {
		t.Errorf("dest: an all-scopes write with the wizard's session = %d, want 204", rec.Code)
	}
	if d := g5bStateDiff(g5bState(t, p.dest.owner), g5bState(t, p.ref.owner)); d != "" {
		t.Fatalf("after the wizard session's write: table state differs: %s", d)
	}

	for _, s := range []struct{ path, body string }{
		{"/api/v0/auth/setup/claim", g5bSetupBody(g5bSetupPassword)},
		{"/api/v0/auth/setup/admin", g5bSetupAdminBody(g5bSetupPassword)},
		{"/api/v0/auth/setup/mfa", g5bSetupBody(g5bSetupPassword)},
	} {
		step("sealed "+s.path, s.path, s.body, http.StatusGone)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times during the wizard, want 0", n)
	}
}

// TestFixture_AuthG5bSetupSealedAnswers410 pins the closed wizard. Since
// coreserve v0.9.22 (core #12776) the seal is setup_completed_at, not
// consumed_at: an envelope consumed by a defer_seal MFA step but not yet
// sealed answers 409 on the three pre-auth steps, while an envelope
// consumed and sealed (what the first admin login's consume statement
// writes) and no envelope at all (no seed) answer 410. Each state answers
// the same for every credential class on both sides and changes no table.
func TestFixture_AuthG5bSetupSealedAnswers410(t *testing.T) {
	_, calls := failingCore(t)
	p := newG5bPair(t)
	creds := []g4Case{
		{name: "no_credential", apply: func(*http.Request) {}},
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)},
	}
	for _, seal := range []struct {
		name, stmt string
		want       int
	}{
		{"consumed, seal deferred", `UPDATE identity_bootstrap_credentials SET consumed_at = now(), sealed_credential = ''`, http.StatusConflict},
		{"consumed envelope", `UPDATE identity_bootstrap_credentials SET setup_completed_at = consumed_at`, http.StatusGone},
		{"no envelope", `DELETE FROM identity_bootstrap_credentials`, http.StatusGone},
	} {
		mustExec(t, p.dest.owner, seal.stmt)
		mustExec(t, p.ref.owner, seal.stmt)
		before := g5bState(t, p.dest.owner)
		for _, s := range []struct{ path, body string }{
			{"/api/v0/auth/setup/claim", g5bSetupBody(g5bSetupPassword)},
			{"/api/v0/auth/setup/admin", g5bSetupAdminBody(g5bSetupPassword)},
			{"/api/v0/auth/setup/mfa", g5bSetupBody(g5bSetupPassword)},
		} {
			for _, c := range creds {
				name := seal.name + ": POST " + s.path + " [" + c.name + "]"
				if got := g5bLeg(t, p, name, g5bCase(s.path, s.body, c)); got.status != seal.want {
					t.Errorf("%s: dest answered %d, want %d", name, got.status, seal.want)
				}
			}
		}
		if d := g5bStateDiff(g5bState(t, p.dest.owner), before); d != "" {
			t.Errorf("%s: a closed step changed the tables: %s", seal.name, d)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the sealed wizard, want 0", n)
	}
}
