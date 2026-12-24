// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// g6aContentionEnv is the G6a dest environment plus an identity_write role
// (the G5b census grants) on the same database, so the dest mounts the G5b
// invitation accept beside the G6a revoke for the revoke-against-accept
// leg.
func g6aContentionEnv(t *testing.T, f *g6aFixture) map[string]string {
	t.Helper()
	role := "g6aiw_" + strings.TrimPrefix(f.sessRole, "g2sess_")
	env := g6aFixtureEnv(t, f)
	env[pgpools.AuthWriteDSNEnv] = g6aCreateRole(t, f.g2Fixture, role, authG5bIdentityWriteGrants)
	return env
}

// g6aCountBody counts answers whose status is code and whose body carries
// marker.
func g6aCountBody(answers []g4RaceAnswer, code int, marker string) int {
	n := 0
	for _, a := range answers {
		if a.status == code && strings.Contains(a.body, marker) {
			n++
		}
	}
	return n
}

// TestFixture_AuthG6aContention runs the ruling's contention fixture
// (G6/G7 ruling section 6): two dest replicas (separate pools on one
// database) with 32 parallel requests each on the same target, against
// the owner-backed reference mux on its own database with the same 64-way
// burst. eshu-api adds no serialization (no mutex, singleflight, advisory
// lock, queue, dedup cache, pool of 1, or retry): the library's primary-key
// conflict targets and row locks are the only arbiter, and the outcomes
// are
//
//   - grant of one assignment: 64 x 200, one changed=true, one active row;
//   - revoke of it: 64 x 200, one changed=true, the row revoked;
//   - grant against revoke: 64 x 200 and one row, active or revoked;
//   - mapping create: 64 x 200, one created=true, one active row; its
//     delete: 64 x 200, one deleted=true; create against delete: 64 x 200
//     and one row (a delete that finds no active mapping answers 200 with
//     deleted=false);
//   - invitation revoke: 64 x 200, one revoked=true;
//   - invitation revoke against the G5b accept (both lock the invitation
//     row): exactly one winner, a 201 accept or a revoked=true revoke;
//   - two partial sign-in-policy PATCHes (one raising idle above the
//     other's absolute): every answer 200 or 400, and the stored row never
//     has absolute < idle, because the merge is validated under the row
//     lock.
//
// Status multisets equal the reference on every leg whose statuses do not
// depend on which request wins (revoke against accept and the policy
// PATCHes, whose winner is timing, assert the invariant on both sides
// instead), no answer is a 5xx, no
// deadlock is recorded, and no request reaches core.
func TestFixture_AuthG6aContention(t *testing.T) {
	core, calls := failingCore(t)
	p := &g6aPair{dest: newG6aFixture(t), ref: newG6aFixture(t)}
	destEnv := g6aContentionEnv(t, p.dest)
	p.destH, p.lib, p.pools = g6aDest(t, core.URL, destEnv)
	p.refH = g2Reference(t, p.ref.owner, g6aContentionEnv(t, p.ref))
	second, _, secondPools := g6aDest(t, core.URL, destEnv)
	if got := p.pools.pg.pools.MaxConns(pgpools.AuthWrite); got != pgpools.DefaultAuthWriteMaxConns {
		t.Fatalf("admin_write max conns = %d, want the production default %d", got, pgpools.DefaultAuthWriteMaxConns)
	}
	dest := []http.Handler{p.destH, second}
	ref := []http.Handler{p.refH, p.refH}
	const n = 32
	admin := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	req := func(method, path, body string) g4Racer {
		return func(int) g4Case { return g6aCase(method, path, body, g4Case{apply: admin}) }
	}
	mixed := func(even, odd g4Racer) g4Racer {
		return func(i int) g4Case {
			if i%2 == 0 {
				return even(i)
			}
			return odd(i)
		}
	}
	both := func(name string, mk g4Racer, check func(side string, db *sql.DB, answers []g4RaceAnswer), deterministic bool) {
		start := time.Now()
		got := g4Race(dest, n, mk)
		destTook := time.Since(start)
		want := g4Race(ref, n, mk)
		// Statuses and wall time only: no body, cookie, or credential.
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
	all200 := func(name, side string, a []g4RaceAnswer) {
		if g4Count(a, http.StatusOK) != 2*n {
			t.Errorf("%s %s: statuses %s, want %d x 200", name, side, g4Statuses(a), 2*n)
		}
	}
	grantPath := "/api/v0/auth/admin/role-assignments"
	grantBody := g6aGrantBody(g6aRaceUser, g6aRaceRole)
	assignment := func(db *sql.DB, status string) int {
		return count(db, `SELECT count(*) FROM identity_membership_roles WHERE user_id = $1 AND role_id = $2 AND status LIKE $3`,
			g6aRaceUser, g6aRaceRole, status)
	}

	both("grant", req(http.MethodPost, grantPath, grantBody), func(side string, db *sql.DB, a []g4RaceAnswer) {
		all200("grant", side, a)
		if c := g6aCountBody(a, http.StatusOK, `"changed":true`); c != 1 {
			t.Errorf("grant %s: %d changed=true answers, want one", side, c)
		}
		if rows, active := assignment(db, "%"), assignment(db, "active"); rows != 1 || active != 1 {
			t.Errorf("grant %s: %d rows (%d active), want one active row", side, rows, active)
		}
	}, true)

	both("revoke", req(http.MethodPost, grantPath+"/revoke", grantBody), func(side string, db *sql.DB, a []g4RaceAnswer) {
		all200("revoke", side, a)
		if c := g6aCountBody(a, http.StatusOK, `"changed":true`); c != 1 {
			t.Errorf("revoke %s: %d changed=true answers, want one", side, c)
		}
		if rows, revoked := assignment(db, "%"), assignment(db, "revoked"); rows != 1 || revoked != 1 {
			t.Errorf("revoke %s: %d rows (%d revoked), want one revoked row", side, rows, revoked)
		}
	}, true)

	both("grant x revoke", mixed(req(http.MethodPost, grantPath, grantBody), req(http.MethodPost, grantPath+"/revoke", grantBody)),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			all200("grant x revoke", side, a)
			if rows, final := assignment(db, "%"), assignment(db, "active")+assignment(db, "revoked"); rows != 1 || final != 1 {
				t.Errorf("grant x revoke %s: %d rows (%d active or revoked), want one final state", side, rows, final)
			}
		}, true)

	mappingPath := "/api/v0/auth/admin/idp-group-mappings"
	mappingBody := g6aMappingBody("pc-act", g6aRaceGroup+"-new", g6aRaceRole)
	mappingDelete := mappingPath + "/" + g6aMappingRef("pc-act", "t-active", "w-1", g6aRaceRole, g2Hash(g6aRaceGroup+"-new"))
	mapping := func(db *sql.DB, status string) int {
		return count(db, `SELECT count(*) FROM identity_provider_group_role_mappings WHERE external_group_hash = $1 AND role_id = $2
AND status LIKE $3`, g2Hash(g6aRaceGroup+"-new"), g6aRaceRole, status)
	}
	both("mapping create", req(http.MethodPost, mappingPath, mappingBody), func(side string, db *sql.DB, a []g4RaceAnswer) {
		all200("mapping create", side, a)
		if c := g6aCountBody(a, http.StatusOK, `"created":true`); c != 1 {
			t.Errorf("mapping create %s: %d created=true answers, want one", side, c)
		}
		if rows, active := mapping(db, "%"), mapping(db, "active"); rows != 1 || active != 1 {
			t.Errorf("mapping create %s: %d rows (%d active), want one active row", side, rows, active)
		}
	}, true)

	both("mapping delete", req(http.MethodDelete, mappingDelete, ""), func(side string, db *sql.DB, a []g4RaceAnswer) {
		all200("mapping delete", side, a)
		if c := g6aCountBody(a, http.StatusOK, `"deleted":true`); c != 1 {
			t.Errorf("mapping delete %s: %d deleted=true answers, want one", side, c)
		}
		if rows, revoked := mapping(db, "%"), mapping(db, "revoked"); rows != 1 || revoked != 1 {
			t.Errorf("mapping delete %s: %d rows (%d revoked), want one revoked row", side, rows, revoked)
		}
	}, true)

	both("mapping create x delete", mixed(req(http.MethodPost, mappingPath, mappingBody), req(http.MethodDelete, mappingDelete, "")),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			all200("mapping create x delete", side, a)
			if rows, final := mapping(db, "%"), mapping(db, "active")+mapping(db, "revoked"); rows != 1 || final != 1 {
				t.Errorf("mapping create x delete %s: %d rows (%d active or revoked), want one final state", side, rows, final)
			}
		}, true)

	invitation := func(db *sql.DB, id string) string {
		var status string
		if err := db.QueryRow(`SELECT status FROM identity_invitations WHERE invite_id = $1`, id).Scan(&status); err != nil {
			t.Fatalf("read invitation status: %v", err)
		}
		return status
	}
	both("invitation revoke", req(http.MethodPost, "/api/v0/auth/local/invitations/"+g6aInviteRace+"/revoke", ""),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			all200("invitation revoke", side, a)
			if c := g6aCountBody(a, http.StatusOK, `"revoked":true`); c != 1 {
				t.Errorf("invitation revoke %s: %d revoked=true answers, want one", side, c)
			}
			if s := invitation(db, g6aInviteRace); s != "revoked" {
				t.Errorf("invitation revoke %s: status %q, want revoked", side, s)
			}
		}, true)

	// The accept bcrypts at the library's cost 10 before it locks the
	// invitation row; the first acceptN of each replica's 32 are accepts
	// (sized by the race build, see g6aAcceptPerReplica), the rest
	// revokes. A loser accept answers 400 and a loser revoke 200 with
	// revoked=false, so the multiset depends on the winner.
	acceptN := g6aAcceptPerReplica(n)
	accept := g4Case{apply: func(*http.Request) {}}
	revokeAccept := func(i int) g4Case {
		if i < acceptN {
			return g5bCase("/api/v0/auth/local/invitations/accept",
				`{"invite_code":"`+g6aInviteAcceptCode+`","login_id":"g6a-race-acceptor","password":"g6a-race-accept-pw-1"}`, accept)
		}
		return g6aCase(http.MethodPost, "/api/v0/auth/local/invitations/"+g6aInviteAccept+"/revoke", "", g4Case{apply: admin})
	}
	both("invitation revoke x accept", revokeAccept, func(side string, db *sql.DB, a []g4RaceAnswer) {
		accepted, revoked := g4Count(a, http.StatusCreated), g6aCountBody(a, http.StatusOK, `"revoked":true`)
		if accepted+revoked != 1 {
			t.Errorf("invitation revoke x accept %s: %d accepts and %d revokes won (statuses %s), want exactly one winner",
				side, accepted, revoked, g4Statuses(a))
		}
		for _, x := range a {
			if x.status != http.StatusOK && x.status != http.StatusCreated && x.status != http.StatusBadRequest {
				t.Errorf("invitation revoke x accept %s: answer %d, want only 200, 201, or 400", side, x.status)
			}
		}
		want := "revoked"
		if accepted == 1 {
			want = "accepted"
		}
		if s := invitation(db, g6aInviteAccept); s != want {
			t.Errorf("invitation revoke x accept %s: status %q, want %q for the winner", side, s, want)
		}
		users := count(db, `SELECT count(*) FROM identity_users WHERE subject_id_hash = $1`, g5bHash("g6a-race-acceptor"))
		if users != accepted {
			t.Errorf("invitation revoke x accept %s: %d accepting users, want %d", side, users, accepted)
		}
	}, false)

	// The seed is idle 3600, absolute 86400. Raising idle to 7200 and
	// lowering absolute to 5400 are each valid alone and inverted
	// together; whichever commits second is judged on the merged row
	// under the lock and answers 400.
	policyPath := "/api/v0/auth/admin/sign-in-policy"
	both("policy idle x absolute", mixed(req(http.MethodPatch, policyPath, `{"idle_timeout_seconds":7200}`),
		req(http.MethodPatch, policyPath, `{"absolute_timeout_seconds":5400}`)),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			for _, x := range a {
				if x.status != http.StatusOK && x.status != http.StatusBadRequest {
					t.Errorf("policy idle x absolute %s: answer %d, want only 200 or 400", side, x.status)
				}
			}
			if g4Count(a, http.StatusOK) == 0 {
				t.Errorf("policy idle x absolute %s: no PATCH committed", side)
			}
			if inv := count(db, `SELECT count(*) FROM identity_sign_in_policies WHERE tenant_id = 't-active'
AND absolute_timeout_seconds < idle_timeout_seconds`); inv != 0 {
				t.Errorf("policy idle x absolute %s: the stored policy has absolute < idle", side)
			}
		}, false)

	// Close the dest pools so their backends exit and flush their
	// statistics, then require no deadlock on the dest database.
	_ = p.pools.pg.pools.Close()
	_ = secondPools.pg.pools.Close()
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

// g6aAcceptPerReplica is the number of bcrypt-hashing accepts in each
// replica's burst of n on the revoke-against-accept leg: half of it
// without -race. The race detector slows the library's bcrypt about 11x
// (g5bRaceBuild, auth_g5b_race_on_test.go): measured on 4 CPUs under
// -race, 2 x 16 accepts take ~5.1s and every request still queued past
// the 4s budget answers the outcome-unknown 503 (39 and 44 of 64 in two
// runs) while the reference (no budget) answers normally. Under -race the
// leg runs 4 accepts per replica, which still races two replicas' accepts
// and revokes on one invitation row; the 4s budget is not raised.
func g6aAcceptPerReplica(n int) int {
	if g5bRaceBuild {
		return 4
	}
	return n / 2
}
