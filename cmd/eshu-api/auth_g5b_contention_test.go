// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// g5bTally is a compact status multiset of a burst, such as "201x1 400x63".
func g5bTally(answers []g4RaceAnswer) string {
	counts := map[int]int{}
	for _, a := range answers {
		counts[a.status]++
	}
	codes := make([]int, 0, len(counts))
	for code := range counts {
		codes = append(codes, code)
	}
	sort.Ints(codes)
	parts := make([]string, len(codes))
	for i, code := range codes {
		parts[i] = fmt.Sprintf("%dx%d", code, counts[code])
	}
	return strings.Join(parts, " ")
}

// TestFixture_AuthG5bContention runs the ruling's contention fixture
// (section 6): two dest replicas (separate pools on one database) with 32
// parallel requests each on the same target, against the owner-backed
// reference mux on its own database with the same 64-way burst. eshu-api
// adds no serialization (no mutex, singleflight, advisory lock, queue,
// dedup cache, pool of 1, or retry): the library's own locks are the only
// arbiter, and the outcomes are
//
//   - bootstrap: one 201, 63 x 400, one bootstrapped user;
//   - accept one invitation: one 201, one accepting user;
//   - invitation create and break-glass enable: 64 x 201 and 64 rows (no
//     dedup is the contract);
//   - MFA reset of one user: 64 x 204 and one active factor;
//   - disable of one user: 64 x 204;
//   - setup/mfa: one 200, the rest 401, 409 or 410, the envelope consumed
//     once (the loser split is timing, so only that multiset is not
//     compared);
//
// The known two-active-credentials race (admin reset x reset and
// setup/admin x setup/admin; the revoke cannot see the other transaction's
// new row under Read Committed, and the active-credential index is not
// unique) is recorded as reference behaviour: the status multisets must
// equal the reference's, and the active credential count is at least one
// on both sides, but no bound on duplicates is asserted (the fix is
// upstream). Status multisets equal the reference everywhere else, no answer
// is a 5xx, no deadlock is recorded, and no request reaches core.
func TestFixture_AuthG5bContention(t *testing.T) {
	core, calls := failingCore(t)
	p := newG5bPair(t, core.URL)
	second, _, secondPools := g5bDest(t, core.URL, g5bFixtureEnv(t, p.dest))
	if got := p.pools.MaxConns(authwrite.IdentityWrite); got != authwrite.DefaultIdentityWriteMaxConns {
		t.Fatalf("identity_write max conns = %d, want the production default %d", got, authwrite.DefaultIdentityWriteMaxConns)
	}
	dest := []http.Handler{p.destH, second}
	ref := []http.Handler{p.refH, p.refH}
	const n = 32
	// hashN is the per-replica burst of the four legs that bcrypt every
	// request at the library's cost 10 before any lock (bootstrap, accept,
	// admin reset, setup/admin). Without -race it is the ruling's 32. The
	// race detector slows bcrypt about 11x: measured on 4 CPUs, 64 such
	// requests take ~0.9-1.0s without -race and ~10s under it, so under
	// -race every one of them would pass the 4s request budget and answer
	// the outcome-unknown 503 while the reference (no budget) answers
	// normally. Under -race those legs run 2 x 4 (~1.3s), which still
	// races two replicas on one row; the 4s budget is not raised (G5 ruling
	// section 8). Every assertion is the same, sized by hashN.
	hashN := n
	if g5bRaceBuild {
		hashN = 4
	}
	shared := bearer(g2FixtureKey)
	post := func(path, body string, apply func(*http.Request)) g4Racer {
		return func(int) g4Case { return g5bCase(path, body, g4Case{apply: apply}) }
	}
	both := func(name string, per int, mk g4Racer, check func(side string, db *sql.DB, answers []g4RaceAnswer), deterministic bool) {
		start := time.Now()
		got := g4Race(dest, per, mk)
		destTook := time.Since(start)
		want := g4Race(ref, per, mk)
		// Statuses and wall time only: no body, code, or credential.
		t.Logf("%s: dest %s in %v, reference %s in %v", name, g5bTally(got), destTook.Round(time.Millisecond),
			g5bTally(want), (time.Since(start) - destTook).Round(time.Millisecond))
		for _, a := range got {
			if a.status >= 500 {
				t.Errorf("%s: dest answered %d", name, a.status)
			}
		}
		if deterministic && g4Statuses(got) != g4Statuses(want) {
			t.Errorf("%s: dest statuses %s, reference %s", name, g4Statuses(got), g4Statuses(want))
		}
		check("dest", p.dest.owner, got)
		check("reference", p.ref.owner, want)
	}
	count := func(db *sql.DB, query string, args ...any) int { return g4Scalar(t, db, query, args...) }
	only := func(name, side string, a []g4RaceAnswer, codes ...int) {
		allowed := map[int]bool{}
		for _, c := range codes {
			allowed[c] = true
		}
		for _, x := range a {
			if !allowed[x.status] {
				t.Errorf("%s %s: answer %d, want only %v", name, side, x.status, codes)
			}
		}
	}

	both("bootstrap", hashN, post("/api/v0/auth/local/bootstrap",
		`{"tenant_id":"t-g5b","workspace_id":"w-1","login_id":"g5b-race-boot","password":"g5b-race-boot-pw-1",`+
			`"recovery_codes":["g5b-race-boot-rc"]}`, shared),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			if g4Count(a, http.StatusCreated) != 1 || g4Count(a, http.StatusBadRequest) != 2*hashN-1 {
				t.Errorf("bootstrap %s: statuses %s, want one 201 and %d x 400", side, g4Statuses(a), 2*hashN-1)
			}
			if u := count(db, `SELECT count(*) FROM identity_users WHERE subject_id_hash = $1`, g5bHash("g5b-race-boot")); u != 1 {
				t.Errorf("bootstrap %s: %d users, want one", side, u)
			}
		}, true)

	both("accept", hashN, post("/api/v0/auth/local/invitations/accept",
		`{"invite_code":"`+g5bInviteRace+`","login_id":"g5b-race-acceptor","password":"g5b-race-accept-pw-1"}`, func(*http.Request) {}),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			if g4Count(a, http.StatusCreated) != 1 || g4Count(a, http.StatusBadRequest) != 2*hashN-1 {
				t.Errorf("accept %s: statuses %s, want one 201 and %d x 400", side, g4Statuses(a), 2*hashN-1)
			}
			if u := count(db, `SELECT count(*) FROM identity_users WHERE subject_id_hash = $1`, g5bHash("g5b-race-acceptor")); u != 1 {
				t.Errorf("accept %s: %d accepting users, want one", side, u)
			}
		}, true)

	both("invitation create", n, post("/api/v0/auth/local/invitations",
		`{"tenant_id":"t-active","workspace_id":"w-1","invitee_handle":"g5b-race-invitee","role_id":"r-reader"}`, shared),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			if g4Count(a, http.StatusCreated) != 2*n {
				t.Errorf("invitation create %s: statuses %s, want %d x 201", side, g4Statuses(a), 2*n)
			}
			if rows := count(db, `SELECT count(*) FROM identity_invitations WHERE invitee_handle_hash = $1`, g5bHash("g5b-race-invitee")); rows != 2*n {
				t.Errorf("invitation create %s: %d rows, want %d", side, rows, 2*n)
			}
		}, true)

	both("break-glass enable", n, post("/api/v0/auth/local/break-glass",
		`{"tenant_id":"t-active","workspace_id":"w-1","subject_id":"g5b-race-bg"}`, shared),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			if g4Count(a, http.StatusCreated) != 2*n {
				t.Errorf("break-glass enable %s: statuses %s, want %d x 201", side, g4Statuses(a), 2*n)
			}
			if rows := count(db, `SELECT count(*) FROM identity_break_glass_windows WHERE subject_id_hash = $1`, g5bHash("g5b-race-bg")); rows != 2*n {
				t.Errorf("break-glass enable %s: %d rows, want %d", side, rows, 2*n)
			}
		}, true)

	// Each reset carries its own recovery code: a code is keyed per user
	// (PRIMARY KEY (user_id, recovery_code_hash)) and a revoked code keeps
	// its row, so a repeated code is the library's 400, not a race.
	var resets atomic.Int64
	both("mfa-reset", n, func(int) g4Case {
		code := fmt.Sprintf("g5b-race-rc-%d", resets.Add(1))
		return g5bCase("/api/v0/auth/local/users/"+g5bRaceMFA+"/mfa-reset", `{"recovery_codes":["`+code+`"]}`, g4Case{apply: shared})
	},
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			only("mfa-reset", side, a, http.StatusNoContent)
			if f := count(db, `SELECT count(*) FROM identity_mfa_factors WHERE user_id = $1 AND status = 'active'`, g5bRaceMFA); f != 1 {
				t.Errorf("mfa-reset %s: %d active factors, want one", side, f)
			}
		}, true)

	both("disable", n, post("/api/v0/auth/local/users/"+g5bRaceDisable+"/disable", `{}`, shared),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			only("disable", side, a, http.StatusNoContent)
			if d := count(db, `SELECT count(*) FROM identity_users WHERE user_id = $1 AND status = 'disabled'`, g5bRaceDisable); d != 1 {
				t.Errorf("disable %s: the user is not disabled", side)
			}
		}, true)

	activeCreds := func(db *sql.DB, user string) int {
		return count(db, `SELECT count(*) FROM identity_local_credentials WHERE user_id = $1 AND status = 'active' AND revoked_at IS NULL`, user)
	}
	both("reset x reset", hashN, post("/api/v0/auth/local/users/"+g5bRaceReset+"/password", `{"password":"g5b-race-reset-pw-1"}`, shared),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			only("reset x reset", side, a, http.StatusNoContent)
			c := activeCreds(db, g5bRaceReset)
			t.Logf("reset x reset %s: %d active credentials (the recorded upstream race may leave more than one)", side, c)
			if c < 1 {
				t.Errorf("reset x reset %s: %d active credentials, want at least one (duplicates are the recorded upstream race)", side, c)
			}
		}, true)

	both("setup/admin x setup/admin", hashN, post("/api/v0/auth/setup/admin", g5bSetupBody(g5bSetupPassword), func(*http.Request) {}),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			only("setup/admin x setup/admin", side, a, http.StatusOK)
			c := activeCreds(db, "u-g5b-admin")
			t.Logf("setup/admin x setup/admin %s: %d active credentials (the recorded upstream race may leave more than one)", side, c)
			if c < 1 {
				t.Errorf("setup/admin x setup/admin %s: %d active credentials, want at least one", side, c)
			}
		}, true)

	// The loser split is timing, not contract: a loser that passed the
	// open check before the winner committed answers 409 (lost the
	// advisory-locked race) or 401 (its credential re-check found the
	// envelope already consumed); one that started after answers 410. The
	// fixture found the 401 leg, which the ruling (section 6) did not
	// list; it is library behaviour on both sides, so the multisets are
	// not compared, only the one winner and the closed loser set.
	both("setup/mfa", n, post("/api/v0/auth/setup/mfa", g5bSetupBody(g5bSetupPassword), func(*http.Request) {}),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			losers := g4Count(a, http.StatusConflict) + g4Count(a, http.StatusGone) + g4Count(a, http.StatusUnauthorized)
			if g4Count(a, http.StatusOK) != 1 || losers != 2*n-1 {
				t.Errorf("setup/mfa %s: statuses %s, want one 200 and %d x 401/409/410", side, g4Statuses(a), 2*n-1)
			}
			if c := count(db, `SELECT count(*) FROM identity_bootstrap_credentials WHERE consumed_at IS NOT NULL AND sealed_credential = ''`); c != 1 {
				t.Errorf("setup/mfa %s: envelope consumed %d times, want once", side, c)
			}
			if f := count(db, `SELECT count(*) FROM identity_mfa_factors WHERE user_id = 'u-g5b-admin' AND status = 'active'`); f != 1 {
				t.Errorf("setup/mfa %s: %d active admin factors, want one", side, f)
			}
		}, false)

	// Close the dest pools so their backends exit and flush their
	// statistics, then require no deadlock on the dest database.
	_ = p.pools.Close()
	_ = secondPools.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if busy := count(p.dest.owner, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()`); busy == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if dl := count(p.dest.owner, `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`); dl != 0 {
		t.Errorf("dest database recorded %d deadlocks, want 0", dl)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
