// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// requireRecoverGenerationsLaneFence drives core's fence through the lane:
// a LOCK TABLE hold by a superuser transaction answers core's 409
// blocked/claim_fence_busy after the cumulative admission budget (about
// 30 s). The claim already committed, so the key strands in_progress: the
// same key answers 409 after the release, and only a new key rebuilds.
// Nothing else changes and no audit row is appended.
func requireRecoverGenerationsLaneFence(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, recoverGenerationsLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	h := b.handler

	// The seed lands before the fence is held: seeding inserts
	// fact_work_items rows, which would block behind our own lock.
	s := recoverGenerationsSeed(t, db, "fb")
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
	a := replayPost(h, recoverGenerationsPath, recoverGenerationsRequest("fb-key", s.scope))
	took := time.Since(start)
	if a.code != http.StatusConflict || a.raw != `{"detail":"blocked/claim_fence_busy","error":"Conflict"}` {
		t.Fatalf("recover behind a held fence = %d %s, want core's 409", a.code, a.raw)
	}
	if took < 25*time.Second {
		t.Fatalf("answered after %s, want about core's 30 s cumulative fence budget, not an instant refusal", took.Round(time.Millisecond))
	}
	t.Logf("fence busy: 409 blocked/claim_fence_busy after %s against a held LOCK TABLE", took.Round(time.Second))
	if got := recoverGenerationsWorkState(t, db, s.succWorkload); got != "succeeded" {
		t.Fatalf("the fenced-out run moved the succeeded row to %q", got)
	}
	// The claim committed before the fence wait, so the key strands
	// in_progress even though the rebuild never ran.
	if got := replayLedger(t, db, "fb-key"); got != "in_progress" {
		t.Fatalf("ledger = %q, want in_progress (claim committed, rebuild fenced out)", got)
	}
	if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
		t.Fatalf("the fenced-out run appended audit rows: %v", delta)
	}
	if err := tx.Rollback(db.ctx); err != nil {
		t.Fatalf("release the fence: %v", err)
	}
	if a := replayPost(h, recoverGenerationsPath, recoverGenerationsRequest("fb-key", s.scope)); a.code != http.StatusConflict {
		t.Fatalf("stranded key after the release = %d %s, want 409 (the key never completes)", a.code, a.raw)
	}
	if a := replayPost(h, recoverGenerationsPath, recoverGenerationsRequest("fb-key-2", s.scope)); a.code != http.StatusOK || a.body["status"] != "recovered" {
		t.Fatalf("fresh key after the release = %d %s, want 200 recovered", a.code, a.raw)
	}
}

// requireRecoverGenerationsLaneContention runs two replicas of the lane
// against the same scope with distinct keys: overlapping recoveries
// serialize on core's table fence (each answers 200, later ones
// convergent, or the fence 409), a live claim loop keeps updating a
// claimed row throughout, and no request deadlocks. It reports the fence
// hold time and the claim throughput before, during, and after the burst.
func requireRecoverGenerationsLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := recoverGenerationsLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[recoverGenerationsWriterMaxConnsEnv] = "4"
	env[recoverGenerationsAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}

	s := recoverGenerationsSeed(t, db, "rc")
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
			got[i] = replayPost(replicas[i%2], recoverGenerationsPath, recoverGenerationsRequest(fmt.Sprintf("rc-key-%d", i), s.scope))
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
			if a.body["status"] != "recovered" {
				t.Fatalf("contention answer = %d %s, want recovered", a.code, a.raw)
			}
		case http.StatusConflict:
			busy++
		default:
			t.Fatalf("contention answer = %d %s, want 200 or the fence 409", a.code, a.raw)
		}
	}
	if ok == 0 {
		t.Fatalf("no recovery won the fence: %d ok, %d busy", ok, busy)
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

// requireRecoverGenerationsLaneCrossOpBurst runs recover-generations,
// reopen, and replay against three separate scopes in one burst with a
// live claim loop running: every answer is 200 or the fence 409, and the
// database records no deadlock. It is the satellite leg of the mixed-fleet
// proof; the core-version actor leg rests on core's committed proof.
func requireRecoverGenerationsLaneCrossOpBurst(t *testing.T, db *retireLiveDB, writer, reopenWriter, replayWriter, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := recoverGenerationsLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[reopenFlag] = "true"
	env[reopenWriterDSNEnv] = db.roleDSN(reopenWriter, "auto")
	env[replayFlag] = "true"
	env[replayWriterDSNEnv] = db.roleDSN(replayWriter, "auto")
	b, _ := bootRetireLane(t, core.URL, env)
	h := b.handler

	rec := recoverGenerationsSeed(t, db, "bx-rec")
	opn := recoverGenerationsSeed(t, db, "bx-opn")
	rpl := recoverGenerationsSeed(t, db, "bx-rpl")
	claimed := rec.scope + "-live-claim"
	past := time.Now().Add(-time.Hour)
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, conflict_key, status,
    attempt_count, lease_owner, claim_until, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', $1, 'claimed', 1, 'fleet', $4, $5, $5, '{}'::jsonb)`,
		claimed, rec.scope, rec.gen, past, past)

	deadlocksBefore := db.deadlocks(t)
	type burstReq struct {
		name string
		body map[string]any
		path string
	}
	reqs := []burstReq{
		{"recover", recoverGenerationsRequest("bx-k-rec", rec.scope), recoverGenerationsPath},
		{"reopen", reopenRequest("bx-k-opn", "workload_materialization", opn.scope, nil), reopenPath},
		{"replay", replayRequest("bx-k-rpl", map[string]any{"work_item_ids": []string{rpl.failedWorkload}}), replayPath},
	}
	got := make([]replayAnswer, len(reqs))
	var wg sync.WaitGroup
	for i := range reqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = replayPost(h, reqs[i].path, reqs[i].body)
		}()
	}
	wg.Wait()
	for i, a := range got {
		if a.code != http.StatusOK && a.code != http.StatusConflict {
			t.Fatalf("burst %s = %d %s, want 200 or the fence 409", reqs[i].name, a.code, a.raw)
		}
	}
	if got[0].code != http.StatusOK {
		t.Fatalf("burst recover = %d %s, want the recover to win its scope", got[0].code, got[0].raw)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during the cross-op burst = %d, want 0", d)
	}
	t.Logf("cross-op burst: recover=%d reopen=%d replay=%d, 0 deadlocks", got[0].code, got[1].code, got[2].code)
}

// requireRecoverGenerationsLaneAllScopes rebuilds two seeded scopes with
// one all_scopes request, measuring the table-lock hold wall time. Both
// scopes converge and the skipped counter stays put.
func requireRecoverGenerationsLaneAllScopes(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, recoverGenerationsLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	h := b.handler

	s1 := recoverGenerationsSeed(t, db, "as1")
	s2 := recoverGenerationsSeed(t, db, "as2")
	before := db.auditReasons(t)
	skippedBefore := replayMetric(t, h, "eshu_dp_recovery_scopes_skipped_total")
	start := time.Now()
	a := replayPost(h, recoverGenerationsPath, recoverGenerationsAllScopesRequest("as-key"))
	wall := time.Since(start)
	if a.code != http.StatusOK || a.body["status"] != "recovered" || recoverGenerationsNumber(a, "enqueued") < 2 {
		t.Fatalf("all_scopes = %d %s, want 200 recovered with both scopes enqueued", a.code, a.raw)
	}
	t.Logf("all_scopes over 2 seeded scopes: %s wall, enqueued %d", wall.Round(time.Millisecond), recoverGenerationsNumber(a, "enqueued"))
	for _, id := range []string{s1.succWorkload, s2.succWorkload} {
		if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = $1`, id); got != 0 {
			t.Fatalf("all_scopes left %s present, want deleted", id)
		}
	}
	if got := replayLedger(t, db, "as-key"); got != "completed" {
		t.Fatalf("ledger = %q, want completed", got)
	}
	if got := replayMetric(t, h, "eshu_dp_recovery_scopes_skipped_total") - skippedBefore; got != 0 {
		t.Fatalf("all_scopes moved the skipped counter by %v, want 0 (no unknown scope)", got)
	}
	if delta := replayAuditDelta(before, db.auditReasons(t)); delta["recover_generations_accepted"] != 1 || len(delta) != 1 {
		t.Fatalf("all_scopes audit delta = %v, want exactly one recover_generations_accepted", delta)
	}
}
