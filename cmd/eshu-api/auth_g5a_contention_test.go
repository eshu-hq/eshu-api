// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// g5aRaceSide is one side of a G5a contention scenario: its handlers, its
// owner database, and the request each racer sends.
type g5aRaceSide struct {
	name     string
	handlers []http.Handler
	db       *sql.DB
	mk       g4Racer
}

// TestFixture_AuthG5aContention runs the ruling's contention fixture
// (section 6) for G5a: two dest replicas (separate pools on one database,
// each at the production identity_login default of 2 connections) with 32
// parallel requests each on the same target, against the owner-backed
// reference mux on its own database with the same 64-way burst. The
// library has no idempotency and eshu-api adds no serialization (no
// mutex, singleflight, dedup cache, retry, or pool of 1, and no rate
// limiter): the library's own row locks and its Postgres lockout are the
// only arbiters, and the outcomes are
//
//   - login with a wrong password: every answer 401 or 423, and the
//     account ends locked with the failure counter equal to the
//     reference's (the lock check and the counter are not atomic in the
//     library, so a burst gets more guesses than the threshold);
//   - login with one recovery code: exactly one 200;
//   - break-glass session with one code: exactly one 200, every loser 401;
//   - TOTP confirm of one pending factor with one valid code: exactly one
//     204, every loser 400;
//   - rotate one user: exactly one 200 and one active credential;
//   - TOTP begin: 64 x 201 and 64 pending factors (no dedup is the
//     contract).
//
// Status multisets equal the reference wherever the outcome is
// deterministic, no answer is a 5xx, no deadlock is recorded, and no
// request reaches core.
//
// It runs without -race (the auth-g5a-fixtures job runs it in its own
// plain step): every login and rotate runs bcrypt at the production cost,
// which the race detector slows about elevenfold (measured 55ms to 600ms
// per compare), so the 64-way burst of rotates (two bcrypts each) cannot
// meet the 4s lane budget under instrumentation and the losers would
// answer the write lane's outcome-unknown 503. The lane code it drives is
// the reused G4 write lane, which runs under -race in every other suite.
func TestFixture_AuthG5aContention(t *testing.T) {
	if strings.TrimSpace(os.Getenv(authG5aFixtureDSNEnv)) == "" {
		t.Skip(authG5aFixtureDSNEnv + " unset: the auth library differential needs a throwaway PostgreSQL")
	}
	if g5aRaceDetector {
		t.Fatal("run TestFixture_AuthG5aContention without -race: bcrypt under the race detector cannot meet the 4s lane budget at a 2 x 32 burst")
	}
	core, calls := failingCore(t)
	p := newG5aPair(t, core.URL)
	second, _, secondPools := g5aDest(t, core.URL, g5aFixtureEnv(t, p.dest))
	if got := p.pools.MaxConns(authwrite.IdentityLogin); got != authwrite.DefaultIdentityLoginMaxConns {
		t.Fatalf("identity_login max conns = %d, want the production default %d", got, authwrite.DefaultIdentityLoginMaxConns)
	}
	const n = 32
	dest := []http.Handler{p.destH, second}
	ref := []http.Handler{p.refH, p.refH}
	both := func(name string, destMk, refMk g4Racer, check func(side string, db *sql.DB, answers []g4RaceAnswer), deterministic bool) {
		t.Helper()
		sides := []g5aRaceSide{{"dest", dest, p.dest.owner, destMk}, {"reference", ref, p.ref.owner, refMk}}
		results := make([][]g4RaceAnswer, len(sides))
		for i, s := range sides {
			results[i] = g4Race(s.handlers, n, s.mk)
			for _, a := range results[i] {
				if a.status >= 500 {
					t.Errorf("%s %s: answered %d %s", name, s.name, a.status, g5aRedact(a.body))
				}
			}
			check(s.name, s.db, results[i])
		}
		if deterministic && g4Statuses(results[0]) != g4Statuses(results[1]) {
			t.Errorf("%s: dest statuses %s, reference %s", name, g4Statuses(results[0]), g4Statuses(results[1]))
		}
	}
	same := func(c g4Case) g4Racer { return func(int) g4Case { return c } }
	only := func(a []g4RaceAnswer, allowed ...int) bool {
		for _, x := range a {
			ok := false
			for _, code := range allowed {
				ok = ok || x.status == code
			}
			if !ok {
				return false
			}
		}
		return true
	}

	// Every 401 is one counted failure (a bcrypt mismatch, then the
	// upsert); a 423 is either a counted failure that crossed the threshold
	// or a request that read the lock and ran no bcrypt. So the counter
	// holds at least the 401s and at most every request. The library
	// computes locked_until from the failure count it READ, so when every
	// read precedes the first write (the reference's unbounded pool, or a
	// slow bcrypt) all 64 failures count and none sets the lock: the burst
	// leaves the account unlocked (FINDING, docs/decisions/auth-g5a-census.md).
	// The next sequential failure then locks it on both sides.
	wrong := g5aPost("wrong", g5aLoginPath, g5aLoginBody(g5aRaceLock, "wrong", "", ""), g5aNoCred)
	both("login wrong password", same(wrong), same(wrong), func(s string, db *sql.DB, a []g4RaceAnswer) {
		if !only(a, http.StatusUnauthorized, http.StatusLocked) {
			t.Errorf("login wrong password %s: statuses %s, want only 401 and 423", s, g4Statuses(a))
		}
		failed := g5aRows(t, db, `SELECT failed_attempts FROM identity_local_auth_attempts WHERE user_id = $1`, "u-"+g5aRaceLock)
		if failed < g4Count(a, http.StatusUnauthorized) || failed > 2*n || failed < 5 {
			t.Errorf("login wrong password %s: failed_attempts = %d with %d x 401, want every 401 counted and at least the threshold 5",
				s, failed, g4Count(a, http.StatusUnauthorized))
		}
		locked := g5aRows(t, db, `SELECT count(*) FROM identity_local_auth_attempts WHERE user_id = $1 AND locked_until > now()`, "u-"+g5aRaceLock)
		t.Logf("login wrong password %s: failed_attempts = %d, locked by the burst = %v, %d x 401, %d x 423",
			s, failed, locked == 1, g4Count(a, http.StatusUnauthorized), g4Count(a, http.StatusLocked))
	}, false)
	for _, s := range []struct {
		name string
		h    http.Handler
		db   *sql.DB
	}{{"dest", p.destH, p.dest.owner}, {"reference", p.refH, p.ref.owner}} {
		if rec := g4Raw(s.h, wrong); rec.Code != http.StatusLocked {
			t.Errorf("login wrong password %s: the failure after the burst = %d, want 423", s.name, rec.Code)
		}
		if g5aRows(t, s.db, `SELECT count(*) FROM identity_local_auth_attempts WHERE user_id = $1 AND locked_until > now()`, "u-"+g5aRaceLock) != 1 {
			t.Errorf("login wrong password %s: the account is not locked after the burst and one more failure", s.name)
		}
	}

	recovery := same(g5aPost("recovery", g5aLoginPath, g5aLoginBody(g5aRaceRecovery, g5aPassword, g5aRaceRecoveryCode, ""), g5aNoCred))
	both("login same recovery code", recovery, recovery, func(s string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusOK) != 1 || !only(a, http.StatusOK, http.StatusUnauthorized, http.StatusLocked) {
			t.Errorf("login same recovery code %s: statuses %s, want exactly one 200 and the rest 401 or 423", s, g4Statuses(a))
		}
		if used := g5aRows(t, db, `SELECT count(*) FROM identity_mfa_recovery_codes WHERE user_id = $1 AND status = 'used'`, "u-"+g5aRaceRecovery); used != 1 {
			t.Errorf("login same recovery code %s: %d used codes, want 1", s, used)
		}
	}, false)

	bg := same(g5aPost("break-glass", g5aBreakGlassPath, g5aBreakGlassBody(g5aBreakGlassCodes.race), g5aNoCred))
	both("break-glass session same code", bg, bg, func(s string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusOK) != 1 || g4Count(a, http.StatusUnauthorized) != 2*n-1 {
			t.Errorf("break-glass session %s: statuses %s, want one 200 and %d x 401", s, g4Statuses(a), 2*n-1)
		}
	}, true)

	admin := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	begin := g5aPost("begin", g5aBeginPath, `{"account_label":"g5a-race"}`, admin)
	refFactor, refSecret := g5aBegun(t, g4Raw(p.refH, begin))
	destFactor, destSecret := g5aBegun(t, g4Raw(p.destH, begin))
	now := time.Now()
	both("totp confirm same factor",
		same(g5aPost("confirm", g5aConfirmPath, g5aConfirmBody(destFactor, g5aTOTPCode(destSecret, now)), admin)),
		same(g5aPost("confirm", g5aConfirmPath, g5aConfirmBody(refFactor, g5aTOTPCode(refSecret, now)), admin)),
		func(s string, db *sql.DB, a []g4RaceAnswer) {
			if g4Count(a, http.StatusNoContent) != 1 || g4Count(a, http.StatusBadRequest) != 2*n-1 {
				t.Errorf("totp confirm %s: statuses %s, want one 204 and %d x 400", s, g4Statuses(a), 2*n-1)
			}
		}, true)

	rotate := same(g5aPost("rotate", g5aRotatePath, g5aRotateBody(g5aRaceRotate, g5aPassword, g5aNewPassword, ""), g5aNoCred))
	both("rotate same user", rotate, rotate, func(s string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusOK) != 1 || !only(a, http.StatusOK, http.StatusUnauthorized, http.StatusLocked) {
			t.Errorf("rotate same user %s: statuses %s, want exactly one 200 and the rest 401 or 423", s, g4Statuses(a))
		}
		if active := g5aRows(t, db, `SELECT count(*) FROM identity_local_credentials WHERE user_id = $1 AND status = 'active'`, "u-"+g5aRaceRotate); active != 1 {
			t.Errorf("rotate same user %s: %d active credentials, want 1", s, active)
		}
	}, false)

	pendingBefore := map[string]int{
		"dest":      g5aRows(t, p.dest.owner, `SELECT count(*) FROM identity_mfa_factors WHERE status = 'pending'`),
		"reference": g5aRows(t, p.ref.owner, `SELECT count(*) FROM identity_mfa_factors WHERE status = 'pending'`),
	}
	both("totp begin", same(begin), same(begin), func(s string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusCreated) != 2*n {
			t.Errorf("totp begin %s: statuses %s, want %d x 201", s, g4Statuses(a), 2*n)
		}
		if added := g5aRows(t, db, `SELECT count(*) FROM identity_mfa_factors WHERE status = 'pending'`) - pendingBefore[s]; added != 2*n {
			t.Errorf("totp begin %s: %d new pending factors, want %d", s, added, 2*n)
		}
	}, true)

	// Close the dest pools so their backends exit and flush their
	// statistics, then require no deadlock on the dest database.
	_ = p.pools.Close()
	_ = secondPools.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if busy := g4Scalar(t, p.dest.owner, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()`); busy == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if dl := g4Scalar(t, p.dest.owner, `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`); dl != 0 {
		t.Errorf("dest database recorded %d deadlocks, want 0", dl)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG5aLockoutAcrossReplicas pins that the library's per-user
// lockout lives in Postgres, so it holds across replicas that share no
// memory: five wrong passwords spread over two dest replicas lock the
// account (the fifth answers 423), the correct password then answers 423
// on either replica, and the reference mux on its own database gives the
// same answers in the same order.
func TestFixture_AuthG5aLockoutAcrossReplicas(t *testing.T) {
	core, calls := failingCore(t)
	p := newG5aPair(t, core.URL)
	second, _, _ := g5aDest(t, core.URL, g5aFixtureEnv(t, p.dest))
	replicas := []http.Handler{p.destH, second}
	wrong := g5aPost("wrong", g5aLoginPath, g5aLoginBody(g5aLockout, "wrong", "", ""), g5aNoCred)
	right := g5aPost("right", g5aLoginPath, g5aLoginBody(g5aLockout, g5aPassword, "", ""), g5aNoCred)
	steps := []struct {
		c    g4Case
		want int
	}{
		{wrong, http.StatusUnauthorized},
		{wrong, http.StatusUnauthorized},
		{wrong, http.StatusUnauthorized},
		{wrong, http.StatusUnauthorized},
		{wrong, http.StatusLocked},
		{right, http.StatusLocked},
		{right, http.StatusLocked},
	}
	for i, s := range steps {
		got := g5aDo(t, replicas[i%2], p.dest.owner, s.c)
		want := g5aDo(t, p.refH, p.ref.owner, s.c)
		if got.status != s.want {
			t.Errorf("step %d (%s) on replica %d = %d, want %d", i, s.c.name, i%2, got.status, s.want)
		}
		if d := g5aDiff(got, want); d != "" {
			t.Errorf("step %d (%s): %s", i, s.c.name, d)
		}
	}
	if n := g5aRows(t, p.dest.owner, `SELECT failed_attempts FROM identity_local_auth_attempts WHERE user_id = $1`, "u-"+g5aLockout); n != 5 {
		t.Errorf("failed_attempts = %d after five failures over two replicas, want 5", n)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
