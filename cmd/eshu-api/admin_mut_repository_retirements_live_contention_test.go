// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// requireRRLaneContention proves the L7 leg over two replicas (two
// independent boots, each with writer and audit pools of 4): six
// concurrent same-key posts for one repo assert invariants, not
// counts (core's measured mix varies), and two requests with
// overlapping repo sets complete without deadlock in sorted lock
// order. Retirement-vs-refinalize and SIGKILL-between-steps legs are
// not run here; the record states they rest on core's proof
// (TestRepositoryRetirementsLeastPrivilegeLive plus the stages and
// concurrency proofs at the pin).
func requireRRLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[repositoryRetirementsWriterMaxConnsEnv] = "4"
	env[repositoryRetirementsAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}
	deadlocksBefore := db.deadlocks(t)

	ref := rrSeedRepo(t, db, "cref")
	refAnswer := rrPost(replicaA.handler, rrRequest([]string{ref.scope}, ref.key))
	if refAnswer.code != http.StatusAccepted {
		t.Fatalf("reference retire = %d %s, want 202", refAnswer.code, refAnswer.raw)
	}
	_, _, refLedger := rrTombstone(t, db, ref.repo)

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
	completed, blocked := 0, 0
	for _, a := range got {
		switch a.code {
		case http.StatusAccepted:
			entry := rrEntry(t, a)
			switch entry["outcome"] {
			case "completed":
				completed++
			case "blocked":
				if reason := entry["blocked_reason"]; reason != "scope_lock_busy" && reason != "derive_lock_busy" {
					t.Fatalf("blocked reason = %v, want one of the designed blocked exits", entry["blocked_reason"])
				}
				blocked++
			default:
				t.Fatalf("202 outcome = %v, want completed or blocked", entry["outcome"])
			}
		case http.StatusBadRequest, http.StatusConflict, http.StatusInternalServerError:
		default:
			t.Fatalf("concurrent answer = %d %s, want 202/400/409/500 only", a.code, a.raw)
		}
	}
	if completed < 1 {
		t.Fatalf("completed = %d of 6, want at least 1", completed)
	}
	if n := rrTombstones(t, db, s.repo); n != 1 {
		t.Fatalf("tombstones for %s = %d, want exactly 1", s.repo, n)
	}
	state, _, ledger := rrTombstone(t, db, s.repo)
	if state != "complete" {
		t.Fatalf("contended tombstone = %q, want complete after the burst", state)
	}
	// The ledger merge is winner-takes-all (a concurrent completion
	// attempt no-ops on complete), so fence-attributed leftover counts
	// vary with fence interleaving. The stable invariant is the scope
	// count: each scope deleted exactly once, which the identical
	// reference seed pins.
	refScopes, contendedScopes := rrLedgerScopes(t, refLedger), rrLedgerScopes(t, ledger)
	if refScopes != contendedScopes || contendedScopes == "" {
		t.Fatalf("scope ledger = %q, reference = %q", contendedScopes, refScopes)
	}
	if n := db.count(t, `SELECT count(*) FROM ingestion_scopes WHERE scope_id = $1`, s.scope); n != 0 {
		t.Fatalf("contended scope survived: %d rows", n)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during same-key burst = %d, want 0", d)
	}
	t.Logf("contention same-key x6: completed %d, blocked %d, scopes=%s", completed, blocked, contendedScopes)

	r1 := rrSeedRepo(t, db, "o1")
	r2 := rrSeedRepo(t, db, "o2")
	r3 := rrSeedRepo(t, db, "o3")
	overlap := make([]skipAnswer, 2)
	var wg2 sync.WaitGroup
	for i, body := range []map[string]any{rrRequest([]string{r1.scope, r2.scope}, "o-key-a"), rrRequest([]string{r2.scope, r3.scope}, "o-key-b")} {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			overlap[i] = rrPost(replicas[i], body)
		}()
	}
	wg2.Wait()
	// Overlapping different-key sets serialize on the open-tombstone
	// index (one winner per repo), never deadlock. The loser 500s on
	// the bounded already-open signal, or, when it resolves after the
	// winner purged a shared repo, 400s naming the unmatched selector.
	// Every repo a 202 reports must really be marked. Every repo then
	// converges on subset retries under either key; only a repo no 202
	// named can still be without a row.
	won := 0
	reported := map[string]string{}
	for _, a := range overlap {
		switch {
		case a.code == http.StatusAccepted:
			entries := rrEntries(t, a)
			if len(entries) != 2 {
				t.Fatalf("overlap 202 names %d repos, want both selectors: %s", len(entries), a.raw)
			}
			for _, entry := range entries {
				id, _ := entry["repository_id"].(string)
				outcome, _ := entry["outcome"].(string)
				if id == "" || (outcome != "completed" && outcome != "blocked") {
					t.Fatalf("overlap 202 entry = %v, want a repository completed or blocked", entry)
				}
				if reported[id] != "completed" {
					reported[id] = outcome
				}
			}
			won++
		case a.code == http.StatusInternalServerError:
		case a.code == http.StatusBadRequest && strings.Contains(a.raw, "no repository matched"):
		default:
			t.Fatalf("overlap answer = %d %s, want 202, the serializing 500, or the post-purge 400", a.code, a.raw)
		}
	}
	if won < 1 {
		t.Fatalf("no overlapping request completed: %v %v", overlap[0].raw, overlap[1].raw)
	}
	for id, outcome := range reported {
		if rrOpenOrComplete(t, db, id) == 0 {
			t.Fatalf("202 reported %s %s but wrote no tombstone", id, outcome)
		}
		if state, _, _ := rrTombstone(t, db, id); outcome == "completed" && state != "complete" {
			t.Fatalf("202 reported %s completed, tombstone state = %q", id, state)
		}
	}
	for _, s := range []rrSeed{r1, r2, r3} {
		rrConvergeRepo(t, replicas[0], db, s, []string{"o-key-a", "o-key-b"})
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during overlap = %d, want 0", d)
	}
	t.Logf("contention overlap: serialized (winners %d), every repo converged, zero deadlocks", won)
}

// rrLedgerScopes renders the scope-deletion half of a rows_deleted
// ledger. Scopes delete exactly once per purge, so this half is
// interleaving-stable while fence-attributed leftover counts are not.
func rrLedgerScopes(t *testing.T, ledger string) string {
	t.Helper()
	var counts map[string]float64
	if err := json.Unmarshal([]byte(ledger), &counts); err != nil {
		t.Fatalf("ledger %q does not parse: %v", ledger, err)
	}
	return fmt.Sprintf("ingestion_scopes=%v", counts["ingestion_scopes"])
}

// rrConvergeRepo drives one repo to complete: each known key retried on
// the repo alone resumes its open rows, and a key with no open row and
// intact scopes opens and completes it. At most one key owns an open
// row per repo, so this terminates. A repo can have no row at all: a
// losing request stops at its first contested repo and marks nothing
// after it, so a missing row means "not complete yet", not a failure.
func rrConvergeRepo(t *testing.T, h http.Handler, db *retireLiveDB, s rrSeed, keys []string) {
	t.Helper()
	for round := range 4 {
		if rrOpenOrComplete(t, db, s.repo) > 0 {
			if state, _, _ := rrTombstone(t, db, s.repo); state == "complete" {
				return
			}
		}
		advanced := false
		for _, key := range keys {
			a := rrPost(h, rrRequest([]string{s.scope}, key))
			if a.code == http.StatusAccepted {
				if entry := rrEntry(t, a); entry["outcome"] == "completed" {
					advanced = true
					break
				}
			}
		}
		if !advanced {
			t.Fatalf("round %d: repo %s did not converge (tombstones=%d)", round, s.repo, rrTombstones(t, db, s.repo))
		}
	}
	if state, _, _ := rrTombstone(t, db, s.repo); state != "complete" {
		t.Fatalf("repo %s not complete after convergence", s.repo)
	}
}
