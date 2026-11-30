// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/base32"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// g5aSessionRead is the G2 session read (GET browser-session) with c, on
// the session pool.
func g5aSessionRead(h http.Handler, c *http.Cookie) *httptest.ResponseRecorder {
	return g4Raw(h, g4Case{method: http.MethodGet, path: "/api/v0/auth/browser-session", apply: withCookie(c, "")})
}

// TestFixture_AuthG5aReadYourWrites pins that a write committed on the
// identity_login pool is visible to the very next request, which resolves
// its credential on the session pool or reads through identity_login
// again: a login's cookie resolves on the G2 read at once; a TOTP factor
// confirmed through the minted session makes the next rotate demand an MFA
// proof at once and accept the TOTP code; a rotate denies the old password
// and admits the new one at once; a break-glass session's cookie resolves
// at once and its code is spent at once. Every auth library pool is
// primary-pinned, so this holds on a replicated primary too.
func TestFixture_AuthG5aReadYourWrites(t *testing.T) {
	core, calls := failingCore(t)
	f := newG5aFixture(t)
	dest, _, _ := g5aDest(t, core.URL, g5aFixtureEnv(t, f))
	login := func(password, totp string) *httptest.ResponseRecorder {
		return g4Raw(dest, g5aPost("login", g5aLoginPath, g5aLoginBody(g5aRYW, password, "", totp), g5aNoCred))
	}
	session, csrf := g5aSessionOf(t, login(g5aPassword, ""))
	if rec := g5aSessionRead(dest, session); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"workspace_id":"w-1"`) {
		t.Fatalf("minted cookie read = %d %s, want 200 in w-1", rec.Code, g5aRedact(rec.Body.String()))
	}
	factor, secret := g5aBegun(t, g4Raw(dest, g5aPost("begin", g5aBeginPath, `{"account_label":"g5a-ryw"}`, withCookie(session, csrf))))
	code := g5aTOTPCode(secret, time.Now())
	if rec := g4Raw(dest, g5aPost("confirm", g5aConfirmPath, g5aConfirmBody(factor, code), withCookie(session, csrf))); rec.Code != http.StatusNoContent {
		t.Fatalf("confirm = %d %s, want 204", rec.Code, g5aRedact(rec.Body.String()))
	}
	rotate := func(current, next, totp string) *httptest.ResponseRecorder {
		body := g5aJSON(map[string]string{"login_id": g5aRYW, "current_password": current, "new_password": next, "totp_code": totp})
		return g4Raw(dest, g5aPost("rotate", g5aRotatePath, body, g5aNoCred))
	}
	if rec := rotate(g5aPassword, g5aNewPassword, ""); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"mfa_required"`) {
		t.Fatalf("rotate right after the confirm = %d %s, want 202 mfa_required: the active factor was not read", rec.Code, g5aRedact(rec.Body.String()))
	}
	rotated, _ := g5aSessionOf(t, rotate(g5aPassword, g5aNewPassword, code))
	if rec := g5aSessionRead(dest, rotated); rec.Code != http.StatusOK {
		t.Fatalf("rotated session read = %d, want 200", rec.Code)
	}
	if rec := login(g5aPassword, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old password right after the rotate = %d, want 401", rec.Code)
	}
	if rec := login(g5aNewPassword, ""); rec.Code != http.StatusOK {
		t.Fatalf("new password right after the rotate = %d, want 200", rec.Code)
	}
	bg := g5aPost("break-glass", g5aBreakGlassPath, g5aBreakGlassBody(g5aBreakGlassCodes.ryw), g5aNoCred)
	glass, _ := g5aSessionOf(t, g4Raw(dest, bg))
	if rec := g5aSessionRead(dest, glass); rec.Code != http.StatusOK {
		t.Fatalf("break-glass session read = %d, want 200", rec.Code)
	}
	if rec := g4Raw(dest, bg); rec.Code != http.StatusUnauthorized {
		t.Fatalf("break-glass code right after its use = %d, want 401", rec.Code)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG5aTOTPBeginConfirmSameDEK pins that the dest seals and
// opens TOTP secrets exactly as the library on core does when both read
// the same DEK (both deployments mount ESHU_AUTH_SECRET_ENC_KEY from the
// one secret): a factor begun on the dest confirms on the owner-backed
// reference and back, the stored handle is a sealed envelope (never the
// secret), and a TOTP login on either side opens the other side's seal. A
// dest on a different DEK cannot confirm a factor the first one sealed.
func TestFixture_AuthG5aTOTPBeginConfirmSameDEK(t *testing.T) {
	core, calls := failingCore(t)
	f := newG5aFixture(t)
	env := g5aFixtureEnv(t, f)
	dest, _, _ := g5aDest(t, core.URL, env)
	ref := g2Reference(t, f.owner, env)
	admin := csrfCookie(g5aCookieTOTP, "csrf-"+g5aCookieTOTP)
	begin := g5aPost("begin", g5aBeginPath, `{"account_label":"g5a-dek"}`, admin)
	confirm := func(h http.Handler, factor string, secret []byte) int {
		return g4Raw(h, g5aPost("confirm", g5aConfirmPath, g5aConfirmBody(factor, g5aTOTPCode(secret, time.Now())), admin)).Code
	}
	factor, secret := g5aBegun(t, g4Raw(dest, begin))
	var handle string
	if err := f.owner.QueryRowContext(context.Background(), `SELECT secret_credential_handle FROM identity_mfa_factors WHERE factor_id = $1`,
		factor).Scan(&handle); err != nil {
		t.Fatalf("read the pending factor: %v", err)
	}
	plain := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
	if handle == "" || strings.Contains(handle, plain) {
		t.Fatalf("the stored TOTP handle (%d bytes) is empty or carries the secret, want a sealed envelope", len(handle))
	}
	if code := confirm(ref, factor, secret); code != http.StatusNoContent {
		t.Fatalf("reference confirm of a dest-sealed factor = %d, want 204", code)
	}
	login := g5aPost("login", g5aLoginPath, g5aLoginBody(g5aTOTPAdmin, g5aPassword, "", g5aTOTPCode(secret, time.Now())), g5aNoCred)
	for name, h := range map[string]http.Handler{"dest": dest, "reference": ref} {
		if rec := g4Raw(h, login); rec.Code != http.StatusOK {
			t.Errorf("%s TOTP login with the dest-sealed factor = %d %s, want 200", name, rec.Code, g5aRedact(rec.Body.String()))
		}
	}
	refFactor, refSecret := g5aBegun(t, g4Raw(ref, begin))
	if code := confirm(dest, refFactor, refSecret); code != http.StatusNoContent {
		t.Fatalf("dest confirm of a reference-sealed factor = %d, want 204", code)
	}

	other := map[string]string{}
	for k, v := range env {
		other[k] = v
	}
	other["ESHU_AUTH_SECRET_ENC_KEY"] = testDEK(t)
	otherDest, _, _ := g5aDest(t, core.URL, other)
	lastFactor, lastSecret := g5aBegun(t, g4Raw(dest, begin))
	if code := confirm(otherDest, lastFactor, lastSecret); code != http.StatusBadRequest {
		t.Fatalf("confirm on a different DEK = %d, want 400", code)
	}
	if n := g5aRows(t, f.owner, `SELECT count(*) FROM identity_mfa_factors WHERE factor_id = $1 AND status = 'pending'`, lastFactor); n != 1 {
		t.Fatalf("the factor a wrong DEK could not open is no longer pending (%d rows)", n)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// g5aEnvelope reads the bootstrap envelope state of g5aBoot.
func g5aEnvelope(t *testing.T, db *sql.DB) (blank bool, consumedAt sql.NullTime) {
	t.Helper()
	if err := db.QueryRowContext(context.Background(), `SELECT sealed_credential = '', consumed_at FROM identity_bootstrap_credentials
WHERE subject_id_hash = $1`, g2Hash(g5aBoot)).Scan(&blank, &consumedAt); err != nil {
		t.Fatalf("read the bootstrap envelope: %v", err)
	}
	return blank, consumedAt
}

// TestFixture_AuthG5aLoginConsumesBootstrapEnvelope pins the first-login
// envelope destroy on the identity_login role, which may blank the envelope
// but never read it: another subject's login and the bootstrap subject's
// failed login leave the envelope sealed; the bootstrap subject's first
// successful login blanks it and stamps consumed_at; a second login keeps
// the first stamp. The owner-backed reference on its own database answers
// and ends the same at every step.
func TestFixture_AuthG5aLoginConsumesBootstrapEnvelope(t *testing.T) {
	core, calls := failingCore(t)
	p := newG5aPair(t, core.URL)
	step := func(name string, c g4Case, wantStatus int) {
		t.Helper()
		want := g5aDo(t, p.refH, p.ref.owner, c)
		got := g5aDo(t, p.destH, p.dest.owner, c)
		if got.status != wantStatus {
			t.Errorf("%s = %d, want %d", name, got.status, wantStatus)
		}
		if d := g5aDiff(got, want); d != "" {
			t.Errorf("%s: %s", name, d)
		}
		if g, w := g5aState(t, p.dest.owner), g5aState(t, p.ref.owner); g != w {
			t.Fatalf("%s: dest state\n%s\nreference state\n%s", name, g, w)
		}
	}
	login := func(user, password string) g4Case {
		return g5aPost("login", g5aLoginPath, g5aLoginBody(user, password, "", ""), g5aNoCred)
	}
	step("other subject login", login(g5aUser, g5aPassword), http.StatusOK)
	step("bootstrap subject wrong password", login(g5aBoot, "wrong"), http.StatusUnauthorized)
	if blank, consumed := g5aEnvelope(t, p.dest.owner); blank || consumed.Valid {
		t.Fatalf("envelope blank %v consumed %v before the bootstrap subject's first login, want sealed and unconsumed", blank, consumed.Valid)
	}
	step("bootstrap subject first login", login(g5aBoot, g5aPassword), http.StatusOK)
	blank, first := g5aEnvelope(t, p.dest.owner)
	if !blank || !first.Valid {
		t.Fatalf("envelope blank %v consumed %v after the first login, want blanked and consumed", blank, first.Valid)
	}
	step("bootstrap subject second login", login(g5aBoot, g5aPassword), http.StatusOK)
	if _, again := g5aEnvelope(t, p.dest.owner); !again.Valid || !again.Time.Equal(first.Time) {
		t.Fatalf("consumed_at moved on the second login, want the first stamp kept")
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
