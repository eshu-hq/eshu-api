// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// g5aCreds is every credential class the gated TOTP pair sees, with the
// denial shapes around it: none, the shared key, CSRF missing and wrong,
// expired and revoked cookies, a non-admin cookie, a cross-tenant admin,
// scoped tokens, and a junk bearer. The public routes take the same
// classes, which they must ignore.
func g5aCreds() []g4Case {
	return []g4Case{
		{name: "no_credential", apply: g5aNoCred},
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "cookie_admin_no_csrf", apply: csrfCookie(g2CookieValid, "")},
		{name: "cookie_admin_bad_csrf", apply: csrfCookie(g2CookieValid, "csrf-wrong")},
		{name: "cookie_non_admin", apply: csrfCookie(g2CookieNarrow, "csrf-"+g2CookieNarrow)},
		{name: "cookie_expired", apply: csrfCookie(g2CookieExpired, "csrf-"+g2CookieExpired)},
		{name: "cookie_revoked", apply: csrfCookie(g2CookieRevoked, "csrf-"+g2CookieRevoked)},
		{name: "cookie_cross_tenant_admin", apply: csrfCookie(g3CookieOther, "csrf-"+g3CookieOther)},
		{name: "scoped_token_valid", apply: bearer(g2TokenValid)},
		{name: "scoped_token_expired", apply: bearer(g2TokenExpired)},
		{name: "bearer_junk", apply: bearer("esk_g5a_unknown")},
		{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)},
	}
}

// g5aPublicCases are the success and denial shapes of the three public
// routes, in an order that keeps every seeded proof alive until its own
// leg: each user takes fewer than five failures, so nothing locks by
// accident, and each one-time code is spent exactly where the case says.
func g5aPublicCases() []g4Case {
	pw, admin := g5aPassword, g5aAdminRecoveryCodes
	cases := []g4Case{
		g5aPost("login malformed", g5aLoginPath, `{"login_id":`, g5aNoCred),
		g5aPost("login empty", g5aLoginPath, `{}`, g5aNoCred),
		g5aPost("login unknown user", g5aLoginPath, g5aLoginBody("g5a-nobody", pw, "", ""), g5aNoCred),
		g5aPost("login success", g5aLoginPath, g5aLoginBody(g5aUser, pw, "", ""), g5aNoCred),
		g5aPost("login wrong password", g5aLoginPath, g5aLoginBody(g5aUser, "wrong", "", ""), g5aNoCred),
		g5aPost("login after one failure", g5aLoginPath, g5aLoginBody(g5aUser, pw, "", ""), g5aNoCred),
		g5aPost("login locked", g5aLoginPath, g5aLoginBody(g5aLocked, pw, "", ""), g5aNoCred),
		g5aPost("login disabled", g5aLoginPath, g5aLoginBody(g5aDisabled, pw, "", ""), g5aNoCred),
		g5aPost("login must change", g5aLoginPath, g5aLoginBody(g5aMustChange, pw, "", ""), g5aNoCred),
		g5aPost("login admin mfa required", g5aLoginPath, g5aLoginBody(g5aAdmin, pw, "", ""), g5aNoCred),
		g5aPost("login admin recovery code", g5aLoginPath, g5aLoginBody(g5aAdmin, pw, admin[0], ""), g5aNoCred),
		g5aPost("login admin spent recovery code", g5aLoginPath, g5aLoginBody(g5aAdmin, pw, admin[0], ""), g5aNoCred),
		g5aPost("login admin wrong totp", g5aLoginPath, g5aLoginBody(g5aAdmin, pw, "", "000000"), g5aNoCred),
		g5aPost("login bootstrap subject", g5aLoginPath, g5aLoginBody(g5aBoot, pw, "", ""), g5aNoCred),
		g5aPost("rotate malformed", g5aRotatePath, `[`, g5aNoCred),
		g5aPost("rotate empty current", g5aRotatePath, g5aRotateBody(g5aRotate, "", g5aNewPassword, ""), g5aNoCred),
		g5aPost("rotate wrong current", g5aRotatePath, g5aRotateBody(g5aRotate, "wrong", g5aNewPassword, ""), g5aNoCred),
		g5aPost("rotate success", g5aRotatePath, g5aRotateBody(g5aRotate, pw, g5aNewPassword, ""), g5aNoCred),
		g5aPost("rotate old password again", g5aRotatePath, g5aRotateBody(g5aRotate, pw, "g5a-third", ""), g5aNoCred),
		g5aPost("login rotated old password", g5aLoginPath, g5aLoginBody(g5aRotate, pw, "", ""), g5aNoCred),
		g5aPost("login rotated new password", g5aLoginPath, g5aLoginBody(g5aRotate, g5aNewPassword, "", ""), g5aNoCred),
		g5aPost("rotate must change", g5aRotatePath, g5aRotateBody(g5aMustChange, pw, g5aNewPassword, ""), g5aNoCred),
		g5aPost("rotate admin mfa required", g5aRotatePath, g5aRotateBody(g5aAdmin, pw, g5aNewPassword, ""), g5aNoCred),
		g5aPost("rotate admin recovery code", g5aRotatePath, g5aRotateBody(g5aAdmin, pw, g5aNewPassword, admin[1]), g5aNoCred),
		g5aPost("break-glass malformed", g5aBreakGlassPath, `{"break_glass_code":1}`, g5aNoCred),
		g5aPost("break-glass unknown code", g5aBreakGlassPath, g5aBreakGlassBody("g5a-bg-nope"), g5aNoCred),
		g5aPost("break-glass expired window", g5aBreakGlassPath, g5aBreakGlassBody(g5aBreakGlassCodes.expired), g5aNoCred),
		g5aPost("break-glass success", g5aBreakGlassPath, g5aBreakGlassBody(g5aBreakGlassCodes.diff), g5aNoCred),
		g5aPost("break-glass spent code", g5aBreakGlassPath, g5aBreakGlassBody(g5aBreakGlassCodes.diff), g5aNoCred),
	}
	// Every credential class on each public route, with a body that
	// touches no seeded row (an unknown login, a wrong code).
	for _, c := range g5aCreds() {
		for _, r := range []struct{ path, body string }{
			{g5aLoginPath, g5aLoginBody("g5a-matrix-nobody", pw, "", "")},
			{g5aRotatePath, g5aRotateBody("g5a-matrix-nobody", pw, g5aNewPassword, "")},
			{g5aBreakGlassPath, g5aBreakGlassBody("g5a-matrix-nope")},
		} {
			cases = append(cases, g5aPost("matrix "+r.path+" ["+c.name+"]", r.path, r.body, c.apply))
		}
	}
	return cases
}

// g5aGatedCases are every credential class on both TOTP routes and their
// slash twins, plus a malformed begin and a confirm of a factor that does
// not exist. The begin legs mint pending factors; the confirm success leg
// runs separately (each side confirms its own factor).
func g5aGatedCases() []g4Case {
	var cases []g4Case
	for _, path := range []string{g5aBeginPath, g5aBeginPath + "/", g5aConfirmPath, g5aConfirmPath + "/"} {
		body := `{"account_label":"g5a-diff"}`
		if strings.HasPrefix(path, g5aConfirmPath) {
			body = g5aConfirmBody("f-g5a-missing", "123456")
		}
		for _, c := range g5aCreds() {
			cases = append(cases, g5aPost(path+" ["+c.name+"]", path, body, c.apply))
		}
	}
	admin := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	return append(cases,
		g5aPost("begin malformed", g5aBeginPath, `{"account_label":`, admin),
		g5aPost("begin empty body", g5aBeginPath, "", admin),
		g5aPost("confirm malformed", g5aConfirmPath, `{`, admin),
	)
}

// TestFixture_AuthG5aDifferential drives the success and denial shapes of
// all five G5a routes, and every credential class on each, through the
// dest boot and the owner-backed reference mux, each on its own
// identically seeded database in the same order, and requires identical
// status, observable headers, normalized body, governance audit rows, and
// table state after every request. Each route must answer 2xx on the dest
// at least once (login, rotate, and break-glass 200, begin 201, confirm
// 204), so a harness that denies everything cannot pass. The dest core
// origin counts calls: none of the G5a requests reaches it, and the
// flag-off control fails closed locally with 503 backend_unavailable
// (unconfigured) and zero core contact.
func TestFixture_AuthG5aDifferential(t *testing.T) {
	core, calls := failingCore(t)
	p := newG5aPair(t, core.URL)
	successes := map[string]bool{}
	destAppends := 0
	check := func(name string, got, want g2Answer, path string) {
		t.Helper()
		if d := g5aDiff(got, want); d != "" {
			t.Errorf("%s: %s", name, d)
		}
		if g, w := g5aState(t, p.dest.owner), g5aState(t, p.ref.owner); g != w {
			t.Fatalf("%s: dest state\n%s\nreference state\n%s", name, g, w)
		}
		if got.status >= 200 && got.status < 300 {
			successes[strings.TrimSuffix(path, "/")] = true
		}
		destAppends += len(got.audit)
	}
	for _, c := range append(g5aPublicCases(), g5aGatedCases()...) {
		want := g5aDo(t, p.refH, p.ref.owner, c)
		got := g5aDo(t, p.destH, p.dest.owner, c)
		check(c.name, got, want, c.path)
	}
	// The confirm success leg: each side begins its own factor for u-1
	// and confirms it with the code of its own secret.
	admin := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	for _, path := range []string{g5aConfirmPath, g5aConfirmPath + "/"} {
		begin := g5aPost("begin for confirm", g5aBeginPath, `{"account_label":"g5a-confirm"}`, admin)
		refFactor, refSecret := g5aBegun(t, g4Raw(p.refH, begin))
		destFactor, destSecret := g5aBegun(t, g4Raw(p.destH, begin))
		_, _ = g3AppendedAudit(t, p.ref.owner), g3AppendedAudit(t, p.dest.owner)
		now := time.Now()
		want := g5aDo(t, p.refH, p.ref.owner, g5aPost("confirm", path, g5aConfirmBody(refFactor, g5aTOTPCode(refSecret, now)), admin))
		got := g5aDo(t, p.destH, p.dest.owner, g5aPost("confirm", path, g5aConfirmBody(destFactor, g5aTOTPCode(destSecret, now)), admin))
		check("confirm success "+path, got, want, path)
	}
	for _, path := range []string{g5aLoginPath, g5aRotatePath, g5aBreakGlassPath, g5aBeginPath, g5aConfirmPath} {
		if !successes[path] {
			t.Errorf("success leg POST %s never answered 2xx on the dest; the fixture is not exercising the library", path)
		}
	}
	if destAppends == 0 {
		t.Fatal("the dest appended no audit rows; the G5a legs are not exercising the wiring audit store")
	}
	if n := auditCounter(t, p.lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v on a live store, want 0", n)
	}
	if n := auditCounter(t, p.lib, "ok"); n < float64(destAppends) {
		t.Errorf("audit counter result=ok = %v, want >= %d appended rows", n, destAppends)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times on the G5a routes, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offRec := g4Raw(off.Handler(""), g5aPost("control", g5aLoginPath, g5aLoginBody("g5a-nobody", g5aPassword, "", ""), g5aNoCred))
	assertAuthFlagOffFailClosed(t, offRec.Code, offRec.Body.String(), calls)
}

// TestFixture_AuthG5aStoreDown points every dest pool and the reference at
// the same dead port (127.0.0.1:1, connection refused), so the comparison
// is like for like: the five routes answer the same on both, never a 2xx,
// and the dest never falls back to core. A second leg takes down only the
// identity_login pool: the chain still resolves on the live session pool,
// the library's own store-failure answer reaches the client, never a 2xx,
// never the relay, never the pool address or role, and no table changes.
func TestFixture_AuthG5aStoreDown(t *testing.T) {
	f := newG5aFixture(t)
	core, calls := failingCore(t)
	live := hostPort(t, f.sessionDSN)
	deadHost := func(dsn string) string {
		if hostPort(t, dsn) != live {
			t.Fatalf("fixture DSNs do not share one host")
		}
		dead := strings.Replace(dsn, "@"+live+"/", "@127.0.0.1:1/", 1)
		if dead == dsn {
			t.Fatalf("fixture DSN carries no user@host to rewrite")
		}
		return dead
	}
	admin := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	legs := []g4Case{
		g5aPost("login", g5aLoginPath, g5aLoginBody(g5aUser, g5aPassword, "", ""), g5aNoCred),
		g5aPost("rotate", g5aRotatePath, g5aRotateBody(g5aRotate, g5aPassword, g5aNewPassword, ""), g5aNoCred),
		g5aPost("break-glass", g5aBreakGlassPath, g5aBreakGlassBody(g5aBreakGlassCodes.diff), g5aNoCred),
		g5aPost("begin", g5aBeginPath, `{"account_label":"g5a-down"}`, admin),
		g5aPost("confirm", g5aConfirmPath, g5aConfirmBody("f-g5a-missing", "123456"), admin),
		g5aPost("begin shared key", g5aBeginPath, `{}`, bearer(g2FixtureKey)),
		g5aPost("begin scoped token", g5aBeginPath, `{}`, bearer(g2TokenValid)),
	}
	env := g5aFixtureEnv(t, f)
	for _, k := range []string{"ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN", "ESHU_API_AUTH_IDENTITY_LOGIN_DSN"} {
		env[k] = deadHost(env[k])
	}
	dest, _, _ := g5aDest(t, core.URL, env)
	refDB, err := sql.Open("pgx", deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("open dead reference: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, c := range legs {
		want := g5aDo(t, ref, f.owner, c)
		got := g5aDo(t, dest, f.owner, c)
		if d := g5aDiff(got, want); d != "" {
			t.Errorf("store down %s: %s", c.name, d)
		}
		if got.status >= 200 && got.status < 300 {
			t.Errorf("store down %s = %d, want a denial or a store failure", c.name, got.status)
		}
	}

	partial := g5aFixtureEnv(t, f)
	partial["ESHU_API_AUTH_IDENTITY_LOGIN_DSN"] = deadHost(partial["ESHU_API_AUTH_IDENTITY_LOGIN_DSN"])
	half, _, _ := g5aDest(t, core.URL, partial)
	before := g5aState(t, f.owner)
	for _, c := range legs {
		rec := g4Raw(half, c)
		body := rec.Body.String()
		if rec.Code >= 200 && rec.Code < 300 {
			t.Errorf("identity_login down %s = %d %s, want a store failure or a denial", c.name, rec.Code, g5aRedact(body))
		}
		if strings.Contains(body, "127.0.0.1") || strings.Contains(body, f.loginRole) {
			t.Errorf("identity_login down %s leaks the pool address or role in its body", c.name)
		}
	}
	if after := g5aState(t, f.owner); after != before {
		t.Errorf("identity_login down: the tables changed\nbefore\n%s\nafter\n%s", before, after)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with a store down, want 0", n)
	}
}
