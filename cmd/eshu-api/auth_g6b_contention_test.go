// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// g6bChanged counts the answers whose body reports changed=true.
func g6bChanged(t *testing.T, answers []g4RaceAnswer) int {
	t.Helper()
	n := 0
	for _, a := range answers {
		if a.status != http.StatusOK {
			continue
		}
		var body struct {
			Changed bool `json:"changed"`
		}
		if err := json.Unmarshal([]byte(a.body), &body); err != nil {
			t.Errorf("a 200 answer is not the write result JSON: %v", err)
			continue
		}
		if body.Changed {
			n++
		}
	}
	return n
}

// TestFixture_AuthG6bContention runs the ruling's contention fixture
// (section 6): two dest replicas (separate pools on one database) with 32
// parallel requests each on the same target, against the owner-backed
// reference mux on its own database with the same 64-way burst. eshu-api
// adds no serialization (no mutex, singleflight, advisory lock, queue,
// dedup cache, pool of 1, or retry): the library's own arbiters (the
// partial unique index on the identity key, and the FOR UPDATE row lock
// on the provider config) are the only ones, and the outcomes are
//
//   - create with one identity key: one 200 and 63 x 409 (the duplicate
//     answer), one config row and one revision;
//   - revert of one config to the same superseded revision: 64 x 200 and
//     exactly one changed=true, one active revision, the target;
//   - update x update of one config: 64 x 200, exactly one active
//     revision, every update's revision kept (64 superseded or active new
//     rows), the config in status draft on its active revision;
//   - disable of one config: 64 x 200, status draft.
//
// Status multisets equal the reference's on every leg, no answer is a 5xx,
// no deadlock is recorded, and no request reaches core.
func TestFixture_AuthG6bContention(t *testing.T) {
	core, calls := failingCore(t)
	p := newG6bPair(t, core.URL)
	second, _, secondPools := g6bDest(t, core.URL, g6bFixtureEnv(t, p.dest))
	if got := p.pools.MaxConns(authwrite.ProviderWrite); got != authwrite.DefaultProviderWriteMaxConns {
		t.Fatalf("provider_write max conns = %d, want the production default %d", got, authwrite.DefaultProviderWriteMaxConns)
	}
	dest := []http.Handler{p.destH, second}
	ref := []http.Handler{p.refH, p.refH}
	const n = 32
	admin := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	post := func(path, body string) g4Racer {
		return func(int) g4Case { return g6bCase(path, body, g4Case{apply: admin}) }
	}
	count := func(db *sql.DB, query string, args ...any) int { return g4Scalar(t, db, query, args...) }
	both := func(name string, mk g4Racer, check func(side string, db *sql.DB, answers []g4RaceAnswer)) {
		start := time.Now()
		got := g4Race(dest, n, mk)
		destTook := time.Since(start)
		want := g4Race(ref, n, mk)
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
	const raceKey = "cid-g6b-race-create"
	var creates atomic.Int64
	both("create same key", func(int) g4Case {
		id := fmt.Sprintf("pc-g6b-race-new-%d", creates.Add(1))
		return g6bCase("/api/v0/auth/admin/provider-configs", g6bOIDCBody(id, raceKey, "g6b-race-secret"), g4Case{apply: admin})
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusOK) != 1 || g4Count(a, http.StatusConflict) != 2*n-1 {
			t.Errorf("create same key %s: statuses %s, want one 200 and %d x 409", side, g5bTally(a), 2*n-1)
		}
		if c := count(db, `SELECT count(*) FROM identity_provider_configs WHERE provider_config_id LIKE 'pc-g6b-race-new-%'`); c != 1 {
			t.Errorf("create same key %s: %d config rows, want one", side, c)
		}
		if r := count(db, `SELECT count(*) FROM identity_provider_config_revisions WHERE provider_config_id LIKE 'pc-g6b-race-new-%'`); r != 1 {
			t.Errorf("create same key %s: %d revisions, want one", side, r)
		}
	})

	activeRevs := func(db *sql.DB) int {
		return count(db, `SELECT count(*) FROM identity_provider_config_revisions WHERE provider_config_id = $1 AND status = 'active'`, g6bRace)
	}
	pointsAtActive := func(db *sql.DB) int {
		return count(db, `SELECT count(*) FROM identity_provider_configs c JOIN identity_provider_config_revisions r
ON r.provider_config_id = c.provider_config_id AND r.revision_id = c.active_revision_id
WHERE c.provider_config_id = $1 AND c.status = 'draft' AND r.status = 'active'`, g6bRace)
	}
	both("revert same target", post("/api/v0/auth/admin/provider-configs/"+g6bRace+"/revert", g6bRevertBody(g6bRaceRev0)),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			if g4Count(a, http.StatusOK) != 2*n {
				t.Errorf("revert same target %s: statuses %s, want %d x 200", side, g5bTally(a), 2*n)
			}
			if c := g6bChanged(t, a); c != 1 {
				t.Errorf("revert same target %s: %d answers changed=true, want one", side, c)
			}
			if r := count(db, `SELECT count(*) FROM identity_provider_config_revisions WHERE provider_config_id = $1
AND revision_id = $2 AND status = 'active'`, g6bRace, g6bRaceRev0); r != 1 || activeRevs(db) != 1 || pointsAtActive(db) != 1 {
				t.Errorf("revert same target %s: the target is not the one active revision the config points at", side)
			}
		})

	var updates atomic.Int64
	both("update x update", func(int) g4Case {
		i := updates.Add(1)
		return g6bCase("/api/v0/auth/admin/provider-configs/"+g6bRace,
			g6bOIDCBody("", fmt.Sprintf("cid-g6b-race-upd-%d", i), "g6b-race-upd-secret"), g4Case{apply: admin})
	}, func(side string, db *sql.DB, a []g4RaceAnswer) {
		if g4Count(a, http.StatusOK) != 2*n {
			t.Errorf("update x update %s: statuses %s, want %d x 200", side, g5bTally(a), 2*n)
		}
		if r := activeRevs(db); r != 1 {
			t.Errorf("update x update %s: %d active revisions, want one", side, r)
		}
		if pointsAtActive(db) != 1 {
			t.Errorf("update x update %s: the config is not draft on its one active revision", side)
		}
		if r := count(db, `SELECT count(*) FROM identity_provider_config_revisions WHERE provider_config_id = $1`, g6bRace); r != 2+2*n {
			t.Errorf("update x update %s: %d revisions, want %d (two seeded plus one per update)", side, r, 2+2*n)
		}
	})

	both("disable", post("/api/v0/auth/admin/provider-configs/"+g6bRace+"/disable", `{}`),
		func(side string, db *sql.DB, a []g4RaceAnswer) {
			if g4Count(a, http.StatusOK) != 2*n {
				t.Errorf("disable %s: statuses %s, want %d x 200", side, g5bTally(a), 2*n)
			}
			if d := count(db, `SELECT count(*) FROM identity_provider_configs WHERE provider_config_id = $1 AND status = 'draft'`, g6bRace); d != 1 {
				t.Errorf("disable %s: the config is not draft", side)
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
