// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
)

// requireRRLaneContention proves the L7 leg over two replicas (two
// independent boots, each with writer and audit pools of 4): six
// concurrent same-key posts for one repo converge to one open fenced
// tombstone without deadlock, and two requests with overlapping repo
// sets complete without deadlock in sorted lock order.
// Retirement-vs-refinalize and SIGKILL-between-steps legs are not run
// here; the record states they rest on core's proof
// (TestRepositoryRetirementsLeastPrivilegeLive plus the stages and
// concurrency proofs at the pin).
func requireRRLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	env := rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[repositoryRetirementsWriterMaxConnsEnv] = "4"
	env[repositoryRetirementsAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, env)
	replicaB, _ := bootRetireLane(t, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}
	deadlocksBefore := db.deadlocks(t)

	s := rrSeedRepo(t, db, "c")
	got := make([]skipAnswer, 6)
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = rrPost(replicas[i%2], rrRequest([]string{s.scope}, s.key))
		}()
	}
	wg.Wait()
	if n := rrTombstones(t, db, s.repo); n != 1 {
		t.Fatalf("tombstones for %s = %d, want exactly 1", s.repo, n)
	}
	final := rrSnap(t, db, s)
	retiring, err := rrCheckBurst(s, got, final)
	if err != nil {
		t.Fatalf("same-key burst: %v", err)
	}
	// A sequential same-key re-POST converges to a retiring duplicate
	// carrying the same retirement id and the full S5 handoff state.
	conv := rrPost(replicaA.handler, rrRequest([]string{s.scope}, s.key))
	if err := rrCheckConverge(s, rrRepoExpect{kind: rrRetiringRow, id: final.id, key: s.key}, conv, rrSnap(t, db, s)); err != nil {
		t.Fatalf("same-key burst converge: %v", err)
	}
	rrRequireFencedRetiring(t, db, s)
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during same-key burst = %d, want 0", d)
	}
	t.Logf("contention same-key x6: retiring %d, converged id=%s", retiring, final.id)

	// Overlapping different-key sets serialize on the open-tombstone
	// index (one tombstone per repo), never deadlock. The concurrent
	// pair races for whichever interleaving core produces; the
	// sequential pair forces winner a, loser 409 without any timing
	// assumption.
	race := rrOverlapLeg(t, db, replicas, "o", true)
	forced := rrOverlapLeg(t, db, replicas, "q", false)
	if forced != "winner a, loser 409" {
		t.Fatalf("sequential overlap = %s, want winner a, loser 409", forced)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during overlap = %d, want 0", d)
	}
	t.Logf("contention overlap: concurrent %s; sequential %s; every repo converged, zero deadlocks", race, forced)
}

// rrOverlapLeg posts {r1,r2} under key a and {r2,r3} under key b, at
// once (concurrent) or a then b, then holds both answers and the
// durable state to core's S5 handoff contract with rrCheckOverlap: one
// 202 retiring naming exactly its own selectors, the loser's 409
// Conflict, and every repo's row explained by an answer. Each repo then
// converges on one sequential retry under the key its expectation
// names: a retiring repo replays 202 retiring duplicate, an unfenced
// marked row resumes and fences, and a repo with no row opens and
// fences. It returns the observed interleaving.
func rrOverlapLeg(t *testing.T, db *retireLiveDB, replicas []http.Handler, prefix string, concurrent bool) string {
	t.Helper()
	r1, r2, r3 := rrSeedRepo(t, db, prefix+"1"), rrSeedRepo(t, db, prefix+"2"), rrSeedRepo(t, db, prefix+"3")
	reqs := [2]rrOverlapReq{{key: prefix + "-key-a", seeds: []rrSeed{r1, r2}}, {key: prefix + "-key-b", seeds: []rrSeed{r2, r3}}}
	var overlap [2]skipAnswer
	var wg sync.WaitGroup
	for i, req := range reqs {
		post := func() {
			overlap[i] = rrPost(replicas[i], rrRequest([]string{req.seeds[0].scope, req.seeds[1].scope}, req.key))
		}
		if !concurrent {
			post()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			post()
		}()
	}
	wg.Wait()
	snap := map[string]rrRowSnap{}
	for _, s := range []rrSeed{r1, r2, r3} {
		snap[s.repo] = rrSnap(t, db, s)
	}
	expect, err := rrCheckOverlap(reqs, overlap, snap)
	if err != nil {
		t.Fatalf("overlap %s: %v\nanswers: %d %s\n%d %s", prefix, err, overlap[0].code, overlap[0].raw, overlap[1].code, overlap[1].raw)
	}
	for _, s := range []rrSeed{r1, r2, r3} {
		a := rrPost(replicas[0], rrRequest([]string{s.scope}, expect[s.repo].key))
		if err := rrCheckConverge(s, expect[s.repo], a, rrSnap(t, db, s)); err != nil {
			t.Fatalf("converge %s: %v", prefix, err)
		}
		rrRequireFencedRetiring(t, db, s)
	}
	winner, loser := "a", overlap[1].code
	if overlap[1].code == http.StatusAccepted {
		winner, loser = "b", overlap[0].code
	}
	return fmt.Sprintf("winner %s, loser %d", winner, loser)
}

// rrSnap reads one repo's single non-readmitted tombstone (the open-repo
// index allows at most one), whether fenced_at is set, and whether its
// scope still exists.
func rrSnap(t *testing.T, db *retireLiveDB, s rrSeed) rrRowSnap {
	t.Helper()
	snap := rrRowSnap{scope: db.count(t, `SELECT count(*) FROM ingestion_scopes WHERE scope_id = $1`, s.scope) == 1}
	if n := rrOpenOrComplete(t, db, s.repo); n > 1 {
		t.Fatalf("repo %s has %d non-readmitted tombstones, want at most 1", s.repo, n)
	} else if n == 1 {
		snap.row = true
		if err := db.admin.QueryRow(db.ctx, `SELECT retirement_id, state, phase, fenced_at IS NOT NULL FROM repository_retirements
WHERE repo_id = $1 AND readmitted_at IS NULL`, s.repo).Scan(&snap.id, &snap.state, &snap.phase, &snap.fenced); err != nil {
			t.Fatalf("read tombstone for %s: %v", s.repo, err)
		}
	}
	return snap
}
