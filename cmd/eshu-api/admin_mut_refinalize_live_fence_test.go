// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// requireRefinalizeLaneFence drives core's fence through the lane: a
// LOCK TABLE hold by a superuser transaction answers core's 409
// blocked/claim_fence_busy after the cumulative admission budget (about
// 30 s), changes nothing, and leaves no ledger or audit row.
func requireRefinalizeLaneFence(t *testing.T, db *retireLiveDB, writer liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, refinalizeLaneEnv(db.roleDSN(writer, "auto")))
	h := b.handler

	// The seed lands before the fence is held: seeding inserts
	// fact_work_items rows, which would block behind our own lock.
	s := refinalizeSeed(t, db, "fb")
	tx, err := db.admin.Begin(db.ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback(db.ctx) })
	if _, err := tx.Exec(db.ctx, `LOCK TABLE fact_work_items IN EXCLUSIVE MODE`); err != nil {
		t.Fatalf("hold the fence: %v", err)
	}
	before := db.auditReasons(t)
	start := time.Now()
	a := replayPost(h, refinalizePath, refinalizeRequest(s.scope))
	took := time.Since(start)
	if a.code != http.StatusConflict || a.raw != `{"detail":"blocked/claim_fence_busy","error":"Conflict"}` {
		t.Fatalf("refinalize behind a held fence = %d %s, want core's 409", a.code, a.raw)
	}
	if took < 25*time.Second {
		t.Fatalf("answered after %s, want about core's 30 s cumulative fence budget, not an instant refusal", took.Round(time.Millisecond))
	}
	t.Logf("fence busy: 409 blocked/claim_fence_busy after %s against a held LOCK TABLE", took.Round(time.Second))
	if got := refinalizeWorkState(t, db, s.succWorkload); got != "succeeded" {
		t.Fatalf("the fenced-out run moved the succeeded row to %q", got)
	}
	if got := db.count(t, `SELECT count(*) FROM admin_replay_requests`); got != 0 {
		t.Fatalf("the fenced-out run wrote %d ledger rows, want 0", got)
	}
	if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
		t.Fatalf("the fenced-out run appended audit rows: %v", delta)
	}
	if err := tx.Rollback(db.ctx); err != nil {
		t.Fatalf("release the fence: %v", err)
	}
	if a := replayPost(h, refinalizePath, refinalizeRequest(s.scope)); a.code != http.StatusOK {
		t.Fatalf("after the fence release = %d %s, want 200", a.code, a.raw)
	}
}

// requireRefinalizeLaneContention runs two replicas of the lane against
// the same scope: overlapping refinalizes serialize on core's table fence
// (each answers 200, later ones convergent), a live claim loop keeps
// updating a claimed row throughout, and no request deadlocks. It reports
// the fence hold time and the claim throughput before, during, and after
// the burst.
func requireRefinalizeLaneContention(t *testing.T, db *retireLiveDB, writer liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := refinalizeLaneEnv(db.roleDSN(writer, "auto"))
	env[refinalizeWriterMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}

	s := refinalizeSeed(t, db, "rc")
	// The claimed row carries an expired lease and the loop only touches
	// updated_at: a live lease would trip core's reducer drain (up to 5
	// minutes per attempt), which is the drain's designed behavior, not
	// contention. The loop still takes ROW EXCLUSIVE on fact_work_items,
	// so it contends with the fence for real.
	claimed := s.scope + "-live-claim"
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, conflict_key, status,
    attempt_count, lease_owner, claim_until, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', $1, 'claimed', 1, 'fleet', $4, $5, $5, '{}'::jsonb)`,
		claimed, s.scope, s.gen, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))

	var claims atomic.Int64
	stop := make(chan struct{})
	var claimWg sync.WaitGroup
	claimWg.Add(1)
	go func() {
		defer claimWg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := db.admin.Exec(db.ctx, `UPDATE fact_work_items SET updated_at = now() WHERE work_item_id = $1`, claimed); err != nil {
				return
			}
			claims.Add(1)
		}
	}()
	claimsBefore := claims.Load()
	time.Sleep(500 * time.Millisecond)
	idleRate := claims.Load() - claimsBefore

	deadlocksBefore := db.deadlocks(t)
	const clients = 6
	got := make([]replayAnswer, clients)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = replayPost(replicas[i%2], refinalizePath, refinalizeRequest(s.scope))
		}()
	}
	wg.Wait()
	wall := time.Since(start)
	during := claims.Load() - claimsBefore - idleRate
	time.Sleep(500 * time.Millisecond)
	after := claims.Load() - claimsBefore - idleRate - during
	close(stop)
	claimWg.Wait()

	ok, busy := 0, 0
	for _, a := range got {
		switch a.code {
		case http.StatusOK:
			ok++
			if a.body["status"] != "accepted" {
				t.Fatalf("contention answer = %d %s, want accepted", a.code, a.raw)
			}
		case http.StatusConflict:
			busy++
		default:
			t.Fatalf("contention answer = %d %s, want 200 or the fence 409", a.code, a.raw)
		}
	}
	if ok == 0 {
		t.Fatalf("no refinalize won the fence: %d ok, %d busy", ok, busy)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = $1`, s.succWorkload); got != 0 {
		t.Fatalf("succeeded row survived contention: still present")
	}
	t.Logf("contention: %d ok + %d fence-busy over 2 replicas x %d clients in %s; claim heartbeats %d/500ms idle, %d during the burst, %d/500ms after; 0 deadlocks",
		ok, busy, clients, wall.Round(time.Millisecond), idleRate, during, after)
}
