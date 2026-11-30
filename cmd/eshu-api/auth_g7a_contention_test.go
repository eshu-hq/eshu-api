// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// g7aFormCase is a g4Case that posts form as an urlencoded ACS body: the
// credential hook runs after g4Case sets its JSON content type, so it
// overrides it.
func g7aFormCase(path, form string) g4Case {
	return g4Case{method: http.MethodPost, path: path, body: form, apply: func(r *http.Request) {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}}
}

// TestFixture_AuthG7aContention runs the ruling's contention fixture
// (section 6) on the SAML routes: two dest replicas (separate pools on one
// database) with 32 parallel requests each, against the owner-backed
// reference mux on its own database with the same 64-way burst. eshu-api
// adds no serialization (no mutex, singleflight, advisory lock, queue,
// dedup cache, pool of 1, or retry): the library's own arbiter, the
// one-shot conditional UPDATE that consumes an AuthnRequest, is the only
// one, and the outcomes are
//
//   - the same ACS post (one SAMLResponse, one RelayState) 64 times: one
//     303 with the session cookies and 63 x the library 401, exactly one
//     session and one replay key;
//   - 64 login starts: 64 x 302 and 64 distinct pending AuthnRequest rows
//     (no dedup is the contract);
//   - 64 distinct admin logins completed at once: 64 ACS answers of 201
//     and 64 sessions. The burst uses the admin subject: a non-admin ACS
//     needs two saml_login connections at once and stalls a 2-connection
//     pool under a burst (TestFixture_AuthG7aReaderACSNeedsTwoConnections,
//     a recorded finding).
//
// Status multisets equal the reference's on every leg, no answer is a 5xx,
// no deadlock is recorded, and no request reaches core.
func TestFixture_AuthG7aContention(t *testing.T) {
	core, calls := failingCore(t)
	p := newG7aPair(t, core.URL)
	second, _, secondPools := g7aDest(t, core.URL, g7aFixtureEnv(t, p.dest, p.idp))
	if got := p.pools.MaxConns(authwrite.SAMLLogin); got != authwrite.DefaultSAMLLoginMaxConns {
		t.Fatalf("saml_login max conns = %d, want the production default %d", got, authwrite.DefaultSAMLLoginMaxConns)
	}
	dest := []http.Handler{p.destH, second}
	ref := []http.Handler{p.refH, p.refH}
	const n = 32
	count := func(db *sql.DB, query string, args ...any) int { return g4Scalar(t, db, query, args...) }
	both := func(name string, mk func(side []http.Handler) g4Racer, check func(side string, db *sql.DB, answers []g4RaceAnswer)) {
		start := time.Now()
		got := g4Race(dest, n, mk(dest))
		destTook := time.Since(start)
		want := g4Race(ref, n, mk(ref))
		// Statuses and wall time only: no body or secret.
		t.Logf("%s: dest %s in %v, reference %s in %v", name, g5bTally(got), destTook.Round(time.Millisecond),
			g5bTally(want), (time.Since(start) - destTook).Round(time.Millisecond))
		for _, a := range got {
			if a.status >= 500 {
				t.Errorf("%s: dest answered %d", name, a.status)
			}
		}
		if g4Statuses(got) != g4Statuses(want) {
			t.Errorf("%s: dest statuses %s, reference %s", name, g5bTally(got), g5bTally(want))
		}
		check("dest", p.dest.owner, got)
		check("reference", p.ref.owner, want)
	}
	sessions := func(db *sql.DB) int {
		return count(db, `SELECT count(*) FROM browser_sessions WHERE subject_class = 'external_saml'`)
	}

	both("same ACS x64", func(side []http.Handler) g4Racer {
		rec, login := g7aStart(t, side[0], "?return_to="+url.QueryEscape(g7aReturnTo))
		if login == nil {
			t.Fatalf("same ACS x64: login start = %d, want the IdP redirect", rec.Code)
		}
		form := acsForm(login.relayState, p.idp.response(t, g7aAssertion{requestID: login.requestID, nameID: g7aNameAdmin}))
		return func(int) g4Case { return g7aFormCase(g7aBase+"/acs", form) }
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusSeeOther) != 1 || g4Count(a, http.StatusUnauthorized) != 2*n-1 {
			t.Errorf("same ACS x64 %s: statuses %s, want one 303 and %d x 401", side, g5bTally(a), 2*n-1)
		}
		if s := sessions(db); s != 1 {
			t.Errorf("same ACS x64 %s: %d sessions, want exactly one", side, s)
		}
		if r := count(db, `SELECT count(*) FROM identity_saml_replay_keys`); r != 1 {
			t.Errorf("same ACS x64 %s: %d replay keys, want one", side, r)
		}
	})

	both("login starts x64", func([]http.Handler) g4Racer {
		return func(int) g4Case {
			return g4Case{method: http.MethodGet, path: g7aBase + "/login", apply: func(*http.Request) {}}
		}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusFound) != 2*n {
			t.Errorf("login starts x64 %s: statuses %s, want %d x 302", side, g5bTally(a), 2*n)
		}
		if r := count(db, `SELECT count(DISTINCT request_id_hash) FROM identity_saml_authn_requests WHERE status = 'pending'`); r != 2*n {
			t.Errorf("login starts x64 %s: %d distinct pending AuthnRequests, want %d", side, r, 2*n)
		}
	})

	both("distinct admin logins x64", func(side []http.Handler) g4Racer {
		forms := make([][]string, len(side))
		for i, h := range side {
			for range n {
				rec, login := g7aStart(t, h, "")
				if login == nil {
					t.Fatalf("distinct admin logins x64: login start = %d, want the IdP redirect", rec.Code)
				}
				forms[i] = append(forms[i], acsForm(login.relayState, p.idp.response(t, g7aAssertion{requestID: login.requestID, nameID: g7aNameAdmin})))
			}
		}
		// g4Race calls mk(i) for replica 0's i first, then replica 1's: a
		// running index hands each request its own form.
		next := 0
		return func(int) g4Case {
			replica, i := next/n, next%n
			next++
			return g7aFormCase(g7aBase+"/acs", forms[replica][i])
		}
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusCreated) != 2*n {
			t.Errorf("distinct admin logins x64 %s: statuses %s, want %d x 201", side, g5bTally(a), 2*n)
		}
		if s := sessions(db); s != 1+2*n {
			t.Errorf("distinct admin logins x64 %s: %d sessions, want %d", side, s, 1+2*n)
		}
	})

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

// TestFixture_AuthG7aReaderACSNeedsTwoConnections pins a library finding
// the contention fixture surfaced (docs/decisions/auth-g7a-census.md,
// upstream ask): the non-admin ACS path resolves the subject with its rows
// still open (core storage/postgres/identity_saml.go:205-262: the
// subject query keeps its connection while the role and grant queries run),
// so one non-admin ACS needs two saml_login connections at once. With the
// dest's saml_login pool capped at one open connection (test-only), the
// admin ACS (one connection at a time) still answers 303 with its session,
// and the reader ACS waits on its own second connection until the 4s lane
// budget and answers the G7 outcome-unknown 503 with no session. On the
// default 2-connection pool the same reader ACS answers 201, so the
// production default holds one in-flight non-admin ACS per replica; a
// burst of them deadlocks the pool until the budget (every one a 503).
// eshu-api adds no limiter or serialization (ruling section 6): the fix is
// upstream (close the rows before the nested queries). The test flips when
// the pinned library fixes it.
func TestFixture_AuthG7aReaderACSNeedsTwoConnections(t *testing.T) {
	core, calls := failingCore(t)
	f := newG7aFixture(t)
	idp := newG7aIdP(t)
	dest, _, pools := g7aDest(t, core.URL, g7aFixtureEnv(t, f, idp))
	if status, header := g7aLogin(t, dest, dest, idp, g7aNameReader, ""); status != http.StatusCreated || g7aSessionCookie(header) == "" {
		t.Fatalf("reader ACS on the default pool = %d, want the 201 with a session", status)
	}
	db, ok := pools.DB(authwrite.SAMLLogin)
	if !ok {
		t.Fatal("no saml_login pool")
	}
	db.SetMaxOpenConns(1)
	if status, header := g7aLogin(t, dest, dest, idp, g7aNameAdmin, "?return_to="+url.QueryEscape(g7aReturnTo)); status != http.StatusSeeOther || g7aSessionCookie(header) == "" {
		t.Fatalf("admin ACS on a one-connection pool = %d, want the 303 with a session", status)
	}
	start := time.Now()
	status, header := g7aLogin(t, dest, dest, idp, g7aNameReader, "")
	if status != http.StatusServiceUnavailable || g7aSessionCookie(header) != "" || header.Get("Retry-After") != "" {
		t.Fatalf("reader ACS on a one-connection pool = %d (session %v, Retry-After %q), want the outcome-unknown 503",
			status, g7aSessionCookie(header) != "", header.Get("Retry-After"))
	}
	if took := time.Since(start); took < 3*time.Second {
		t.Errorf("reader ACS answered in %v, want the stall to the 4s lane budget", took.Round(time.Millisecond))
	}
	if n := g7aCount(t, f.owner, `SELECT count(*) FROM browser_sessions WHERE subject_class = 'external_saml'`); n != 2 {
		t.Errorf("SAML sessions = %d, want 2 (the default-pool reader and the admin; the stalled reader minted none)", n)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}
