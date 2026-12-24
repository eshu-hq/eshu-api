// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// g4Racer is the per-request half of a contention scenario: request i of
// one replica.
type g4Racer func(i int) g4Case

// g4RaceAnswer is one contention answer and when it was written.
type g4RaceAnswer struct {
	status int
	body   string
	at     time.Time
}

// g4Race fires perReplica requests at every handler at once (released
// together) and returns every answer.
func g4Race(handlers []http.Handler, perReplica int, mk g4Racer) []g4RaceAnswer {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		out   []g4RaceAnswer
		start = make(chan struct{})
	)
	for _, h := range handlers {
		for i := range perReplica {
			wg.Add(1)
			go func(h http.Handler, c g4Case) {
				defer wg.Done()
				<-start
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, c.request())
				a := g4RaceAnswer{status: rec.Code, body: rec.Body.String(), at: time.Now().UTC()}
				mu.Lock()
				out = append(out, a)
				mu.Unlock()
			}(h, mk(i))
		}
	}
	close(start)
	wg.Wait()
	return out
}

// g4Statuses is the sorted status multiset of answers.
func g4Statuses(answers []g4RaceAnswer) string {
	codes := make([]int, len(answers))
	for i, a := range answers {
		codes[i] = a.status
	}
	sort.Ints(codes)
	return fmt.Sprint(codes)
}

// g4Count counts answers with status code.
func g4Count(answers []g4RaceAnswer, code int) int {
	n := 0
	for _, a := range answers {
		if a.status == code {
			n++
		}
	}
	return n
}

// g4Scalar runs one integer query on db.
func g4Scalar(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("query %.60q: %v", query, err)
	}
	return n
}

// TestFixture_AuthG4Contention runs the ruling's contention fixture
// (section 4): two dest replicas (separate pools on one database) with 32
// parallel requests each on the same row, against the owner-backed
// reference mux on its own database with the same 64-way burst. The
// library has no idempotency and eshu-api adds no serialization (no
// mutex, singleflight, advisory lock, queue, dedup cache, pool of 1, or
// retry): the row lock is the only arbiter, and the outcomes are
//
//   - rotate one token: exactly one 201, every loser 400 (an all-scopes
//     caller), one new active row and the old one revoked, no orphan;
//   - revoke one token: exactly one 204;
//   - rotate against revoke on one token: exactly one winner, never the
//     old and a new token both active;
//   - logout one session: only 204 or the chain's 401, and revoked_at
//     keeps the first commit's value;
//   - switch one session to two workspaces: tenant, workspace and policy
//     revision come from one target, never mixed;
//   - create sessions and tokens: 64 distinct rows, 64 x 201.
//
// Status multisets equal the reference wherever the outcome is
// deterministic, no answer is a 5xx, no deadlock is recorded, and no
// request reaches core.
func TestFixture_AuthG4Contention(t *testing.T) {
	core, calls := failingCore(t)
	p := newG4Pair(t, core.URL)
	second, _, secondPools := g4Dest(t, core.URL, g4FixtureEnv(t, p.dest))
	if got := p.pools.pg.pools.MaxConns(pgpools.AuthWrite); got != pgpools.DefaultAuthWriteMaxConns {
		t.Fatalf("session_write max conns = %d, want the production default %d", got, pgpools.DefaultAuthWriteMaxConns)
	}
	dest := []http.Handler{p.destH, second}
	ref := []http.Handler{p.refH, p.refH}
	const n = 32
	shared := bearer(g2FixtureKey)
	tokenPath := func(id, op string) string { return "/api/v0/auth/local/api-tokens/" + id + "/" + op }
	both := func(name string, mk g4Racer, check func(side string, db *sql.DB, answers []g4RaceAnswer), deterministic bool) {
		got, want := g4Race(dest, n, mk), g4Race(ref, n, mk)
		for _, a := range got {
			if a.status >= 500 {
				t.Errorf("%s: dest answered %d %q", name, a.status, a.body)
			}
		}
		if deterministic && g4Statuses(got) != g4Statuses(want) {
			t.Errorf("%s: dest statuses %s, reference %s", name, g4Statuses(got), g4Statuses(want))
		}
		check("dest", p.dest.owner, got)
		check("reference", p.ref.owner, want)
	}
	tokenRows := func(db *sql.DB, label, status string) int {
		return g4Scalar(t, db, `SELECT count(*) FROM identity_token_metadata WHERE display_label = $1 AND status = $2`, label, status)
	}

	both("rotate", func(int) g4Case {
		return g4Case{method: http.MethodPost, path: tokenPath(g4TokenRaceRotate, "rotate"), body: g4RotateBody, apply: shared}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusCreated) != 1 || g4Count(a, http.StatusBadRequest) != 2*n-1 {
			t.Errorf("rotate %s: statuses %s, want one 201 and %d x 400", side, g4Statuses(a), 2*n-1)
		}
		if active, revoked := tokenRows(db, g4TokenRaceRotate, "active"), tokenRows(db, g4TokenRaceRotate, "revoked"); active != 1 || revoked != 1 {
			t.Errorf("rotate %s: %d active and %d revoked rows, want one new active and the old revoked", side, active, revoked)
		}
		if g4Scalar(t, db, `SELECT count(*) FROM identity_token_metadata WHERE token_id = $1 AND status = 'revoked'`, g4TokenRaceRotate) != 1 {
			t.Errorf("rotate %s: the old token is not the revoked row", side)
		}
	}, true)

	both("revoke", func(int) g4Case {
		return g4Case{method: http.MethodPost, path: tokenPath(g4TokenRaceRevoke, "revoke"), body: g4RevokeBody, apply: shared}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusNoContent) != 1 || g4Count(a, http.StatusBadRequest) != 2*n-1 {
			t.Errorf("revoke %s: statuses %s, want one 204 and %d x 400", side, g4Statuses(a), 2*n-1)
		}
	}, true)

	both("rotate vs revoke", func(i int) g4Case {
		if i%2 == 0 {
			return g4Case{method: http.MethodPost, path: tokenPath(g4TokenRaceBoth, "rotate"), body: g4RotateBody, apply: shared}
		}
		return g4Case{method: http.MethodPost, path: tokenPath(g4TokenRaceBoth, "revoke"), body: g4RevokeBody, apply: shared}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if wins := g4Count(a, http.StatusCreated) + g4Count(a, http.StatusNoContent); wins != 1 || g4Count(a, http.StatusBadRequest) != 2*n-1 {
			t.Errorf("rotate vs revoke %s: statuses %s, want exactly one winner and %d x 400", side, g4Statuses(a), 2*n-1)
		}
		if active := tokenRows(db, g4TokenRaceBoth, "active"); active > 1 {
			t.Errorf("rotate vs revoke %s: %d active rows, want the old and a new never both active", side, active)
		}
		if g4Scalar(t, db, `SELECT count(*) FROM identity_token_metadata WHERE token_id = $1 AND status = 'revoked'`, g4TokenRaceBoth) != 1 {
			t.Errorf("rotate vs revoke %s: the old token is still active", side)
		}
	}, false)

	both("logout", func(int) g4Case {
		return g4Case{method: http.MethodDelete, path: "/api/v0/auth/browser-session", apply: csrfCookie(g4CookieLogoutRace, "csrf-"+g4CookieLogoutRace)}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		first := time.Time{}
		for _, x := range a {
			switch x.status {
			case http.StatusNoContent:
				if first.IsZero() || x.at.Before(first) {
					first = x.at
				}
			case http.StatusUnauthorized:
			default:
				t.Errorf("logout %s: answer %d %q, want only 204 or the chain 401", side, x.status, x.body)
			}
		}
		if first.IsZero() {
			t.Fatalf("logout %s: no 204", side)
		}
		var revoked time.Time
		if err := db.QueryRowContext(context.Background(), `SELECT revoked_at FROM browser_sessions WHERE session_hash = $1`,
			g2Hash(g4CookieLogoutRace)).Scan(&revoked); err != nil {
			t.Fatalf("logout %s: read revoked_at: %v", side, err)
		}
		if revoked.After(first) {
			t.Errorf("logout %s: revoked_at %s is later than the first 204 at %s; a later logout overwrote it", side, revoked, first)
		}
	}, false)

	targets := []struct{ workspace, policy string }{{"w-1", "sha256:5eed0e1a"}, {"w-2", g4PolicyW2}}
	both("switch", func(i int) g4Case {
		return g4Case{
			method: http.MethodPatch, path: "/api/v0/auth/browser-session/context",
			body:  `{"tenant_id":"t-active","workspace_id":"` + targets[i%2].workspace + `"}`,
			apply: csrfCookie(g4CookieSwitchRace, "csrf-"+g4CookieSwitchRace),
		}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		for _, x := range a {
			if x.status != http.StatusOK && x.status != http.StatusUnauthorized {
				t.Errorf("switch %s: answer %d %q, want 200 or the chain 401", side, x.status, x.body)
			}
		}
		if g4Count(a, http.StatusOK) == 0 {
			t.Errorf("switch %s: no 200", side)
		}
		var tenant, workspace, policy string
		if err := db.QueryRowContext(context.Background(), `SELECT tenant_id, workspace_id, policy_revision_hash FROM browser_sessions
WHERE session_hash = $1`, g2Hash(g4CookieSwitchRace)).Scan(&tenant, &workspace, &policy); err != nil {
			t.Fatalf("switch %s: read session: %v", side, err)
		}
		consistent := false
		for _, tg := range targets {
			consistent = consistent || (tenant == "t-active" && workspace == tg.workspace && policy == tg.policy)
		}
		if !consistent {
			t.Errorf("switch %s: session is %s/%s with policy %s, a mix of the two targets", side, tenant, workspace, policy)
		}
	}, false)

	sessionsBefore := map[string]int{"dest": userSessions(t, p.dest.owner), "reference": userSessions(t, p.ref.owner)}
	both("create session", func(int) g4Case {
		return g4Case{method: http.MethodPost, path: "/api/v0/auth/browser-session", apply: bearer(g2TokenValid)}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusCreated) != 2*n {
			t.Errorf("create session %s: statuses %s, want %d x 201", side, g4Statuses(a), 2*n)
		}
		if added := userSessions(t, db) - sessionsBefore[side]; added != 2*n {
			t.Errorf("create session %s: %d new rows, want %d distinct", side, added, 2*n)
		}
	}, true)

	both("create token", func(int) g4Case {
		return g4Case{method: http.MethodPost, path: "/api/v0/auth/local/api-tokens", body: g4TokenBody("g4-race-create"), apply: shared}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusCreated) != 2*n {
			t.Errorf("create token %s: statuses %s, want %d x 201", side, g4Statuses(a), 2*n)
		}
		if rows := g4Scalar(t, db, `SELECT count(DISTINCT token_id) FROM identity_token_metadata WHERE display_label = 'g4-race-create'`); rows != 2*n {
			t.Errorf("create token %s: %d distinct rows, want %d", side, rows, 2*n)
		}
	}, true)

	// Close the dest pools so their backends exit and flush their
	// statistics, then require no deadlock on the dest database.
	_ = p.pools.pg.pools.Close()
	_ = secondPools.pg.pools.Close()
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

// userSessions counts the sessions a scoped token minted (subject_class
// user; the seed holds only local_user sessions).
func userSessions(t *testing.T, db *sql.DB) int {
	t.Helper()
	return g4Scalar(t, db, `SELECT count(*) FROM browser_sessions WHERE subject_class = 'user'`)
}
