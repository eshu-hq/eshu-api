// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// g6dTally counts the 200 answers by shape: a passing probe, an enable or
// disable status result (no revision id), and an update (a new revision
// id).
func g6dTally(t *testing.T, answers []g4RaceAnswer) (probesOK, statusFlips, updates int) {
	t.Helper()
	for _, a := range answers {
		if a.status != http.StatusOK {
			continue
		}
		var body struct {
			OK         *bool  `json:"ok"`
			RevisionID string `json:"revision_id"`
			Status     string `json:"status"`
		}
		if err := json.Unmarshal([]byte(a.body), &body); err != nil {
			t.Errorf("a 200 answer is not library JSON: %v", err)
			continue
		}
		switch {
		case body.OK != nil:
			if *body.OK {
				probesOK++
			}
		case body.RevisionID != "":
			updates++
		case body.Status == "active":
			statusFlips++
		}
	}
	return probesOK, statusFlips, updates
}

// TestFixture_AuthG6dContention runs the ruling's contention fixture
// (section 6): two dest replicas (separate pools on one database, each
// mounting G6b beside G6d, as one image does) with 32 parallel requests
// each on the same target, against the owner-backed reference mux on its
// own database with the same 64-way burst. eshu-api adds no serialization
// (no mutex, singleflight, advisory lock, queue, dedup cache, pool of 1,
// or retry): the library's own arbiter, the FOR UPDATE row lock on the
// provider config with the tested-revision compare inside it, is the only
// one, and the outcomes are
//
//   - test-connection x test-connection: 64 x 200, every probe passing,
//     no row changed;
//   - enable x enable: 64 x 200, each an active status result, the config
//     active on its one active revision;
//   - enable vs update (32 each, interleaved per replica): no 5xx; every
//     update 200 with a new revision; every enable 200 or 409 (the stale
//     tested revision); the config ends on exactly one active revision.
//
// The first two legs' status multisets equal the reference's; the third
// leg's split between enable 200 and 409 depends on the interleaving, so
// both sides are held to the same invariants instead. No answer is a 5xx,
// no deadlock is recorded, the mock IdP is the only outbound target, and
// no request reaches core.
func TestFixture_AuthG6dContention(t *testing.T) {
	core, calls := failingCore(t)
	p := newG6dPair(t, core.URL)
	env := g6dWithProviderWrite(t, p.dest, g6dFixtureEnv(t, p.dest))
	first, _, firstPools := g6dDest(t, core.URL, env)
	second, _, secondPools := g6dDest(t, core.URL, maps.Clone(env))
	if got := firstPools.pg.pools.MaxConns(pgpools.AuthWrite); got != pgpools.DefaultAuthWriteMaxConns {
		t.Fatalf("provider_probe max conns = %d, want the production default %d", got, pgpools.DefaultAuthWriteMaxConns)
	}
	dest := []http.Handler{first, second}
	ref := []http.Handler{p.refH, p.refH}
	const n = 32
	count := func(db *sql.DB, query string, args ...any) int { return g4Scalar(t, db, query, args...) }
	activeRevs := func(db *sql.DB) int {
		return count(db, `SELECT count(*) FROM identity_provider_config_revisions WHERE provider_config_id = $1 AND status = 'active'`, g6dRace)
	}
	race := func(name string, mk g4Racer, equal bool, check func(side string, db *sql.DB, answers []g4RaceAnswer)) {
		start := time.Now()
		got := g4Race(dest, n, mk)
		destTook := time.Since(start)
		want := g4Race(ref, n, mk)
		// Statuses and wall time only: no body or secret.
		t.Logf("%s: dest %s in %v, reference %s in %v", name, g5bTally(got), destTook.Round(time.Millisecond),
			g5bTally(want), (time.Since(start) - destTook).Round(time.Millisecond))
		for _, a := range append(append([]g4RaceAnswer(nil), got...), want...) {
			if a.status >= 500 {
				t.Errorf("%s: answered %d", name, a.status)
			}
		}
		if equal && g4Statuses(got) != g4Statuses(want) {
			t.Errorf("%s: dest statuses %s, reference %s", name, g5bTally(got), g5bTally(want))
		}
		check("dest", p.dest.owner, got)
		check("reference", p.ref.owner, want)
	}
	post := func(path string) g4Racer {
		return func(int) g4Case { return g6bCase(path, `{}`, g4Case{apply: g6dAdmin}) }
	}

	before := g6bState(t, p.dest.owner)
	race("test-connection x test-connection", post(g6dTestPath(g6dOIDC)), true, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if ok, _, _ := g6dTally(t, a); ok != 2*n {
			t.Errorf("test-connection %s: %d passing probes of %s, want %d", side, ok, g5bTally(a), 2*n)
		}
	})
	if d := g5bStateDiff(g6bState(t, p.dest.owner), before); d != "" {
		t.Errorf("test-connection x test-connection changed the tables: %s", d)
	}

	race("enable x enable", post(g6dEnablePath(g6dRace)), true, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if _, flips, _ := g6dTally(t, a); flips != 2*n {
			t.Errorf("enable x enable %s: %d active results of %s, want %d", side, flips, g5bTally(a), 2*n)
		}
		if s := count(db, `SELECT count(*) FROM identity_provider_configs WHERE provider_config_id = $1 AND status = 'active'`, g6dRace); s != 1 || activeRevs(db) != 1 {
			t.Errorf("enable x enable %s: the config is not active on one active revision", side)
		}
	})

	var updates atomic.Int64
	race("enable vs update", func(i int) g4Case {
		if i%2 == 0 {
			return g6bCase(g6dEnablePath(g6dRace), `{}`, g4Case{apply: g6dAdmin})
		}
		body := g6dOIDCBody(t, "", p.idp.srv.URL, fmt.Sprintf("cid-g6d-race-upd-%d", updates.Add(1)), "g6d-race-upd-secret", true)
		return g6bCase(g6dBase+g6dRace, body, g4Case{apply: g6dAdmin})
	}, false, func(side string, db *sql.DB, a []g4RaceAnswer) {
		_, flips, upd := g6dTally(t, a)
		if upd != n || flips+g4Count(a, http.StatusConflict) != n || g4Count(a, http.StatusOK)+g4Count(a, http.StatusConflict) != 2*n {
			t.Errorf("enable vs update %s: %s with %d updates and %d enables served, want %d updates and every enable 200 or 409",
				side, g5bTally(a), upd, flips, n)
		}
		if activeRevs(db) != 1 {
			t.Errorf("enable vs update %s: %d active revisions, want one", side, activeRevs(db))
		}
	})

	// Close the dest pools so their backends exit and flush their
	// statistics, then require no deadlock on the dest database.
	_ = p.pools.pg.pools.Close()
	_ = firstPools.pg.pools.Close()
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
