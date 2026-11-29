// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// requireReopenLaneFence drives core's row locks through the lane, each
// held by a superuser transaction the test controls:
//
//   - a succeeded row another transaction holds is skipped (FOR UPDATE
//     SKIP LOCKED) and stays succeeded;
//   - a generation rollover committed while the reopen waits on the scope
//     row fence is picked up: the reopen acts on the new generation only;
//   - a scope row held past core's 5 s lock_timeout answers core's 500,
//     strands the key in_progress (a retry answers 409), changes nothing,
//     and counts one failed lane request.
func requireReopenLaneFence(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, reopenLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	h := b.handler
	begin := func(t *testing.T) pgx.Tx {
		t.Helper()
		tx, err := db.admin.Begin(db.ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		t.Cleanup(func() { _ = tx.Rollback(db.ctx) })
		return tx
	}
	txExec := func(t *testing.T, tx pgx.Tx, query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(db.ctx, query, args...); err != nil {
			t.Fatalf("exec %.60q: %v", query, err)
		}
	}

	t.Run("locked row skipped", func(t *testing.T) {
		s := reopenSeed(t, db, "fs", 0)
		tx := begin(t)
		txExec(t, tx, `SELECT work_item_id FROM fact_work_items WHERE work_item_id = $1 FOR UPDATE`, s.succWorkload)
		a := replayPost(h, reopenPath, reopenRequest("fs-key", "workload_materialization", s.scope, nil))
		if a.code != http.StatusOK || reopenNumber(a, "reopened_reducer_count") != 0 {
			t.Fatalf("reopen over a locked row = %d %s, want 200 with nothing reopened", a.code, a.raw)
		}
		_ = tx.Rollback(db.ctx)
		if got := reopenState(t, db, s.succWorkload); got != "succeeded/-/false/3" {
			t.Fatalf("locked row = %q, want it skipped and still succeeded", got)
		}
	})

	t.Run("rollover during the fence wait", func(t *testing.T) {
		s := reopenSeed(t, db, "fr", 0)
		newGen, newRow := "fr-gen-2", "fr-succ-new"
		now := time.Now().UTC()
		tx := begin(t)
		txExec(t, tx, `UPDATE scope_generations SET status = 'superseded' WHERE generation_id = $1`, s.genActive)
		txExec(t, tx, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $3, $3, 'active', '{}'::jsonb)`, newGen, s.scope, now.Add(time.Second))
		txExec(t, tx, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status,
    attempt_count, failure_message, created_at, updated_at, payload)
VALUES ($1, $2, $3, 'reducer', 'workload_materialization', 'succeeded', 3, 'boom', $4, $4, '{}'::jsonb)`, newRow, s.scope, newGen, now)
		txExec(t, tx, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, s.scope, newGen)

		done := make(chan replayAnswer, 1)
		go func() {
			done <- replayPost(h, reopenPath, reopenRequest("fr-key", "workload_materialization", s.scope, nil))
		}()
		waitEvent := ""
		for deadline := time.Now().Add(4 * time.Second); waitEvent == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			waitEvent = replayText(t, db, `SELECT COALESCE(max(wait_event), '') FROM pg_stat_activity
WHERE usename = $1 AND wait_event_type = 'Lock'`, writer.name)
		}
		if waitEvent == "" {
			t.Fatal("the reopen never waited on a lock behind the rollover: the fence was not exercised")
		}
		t.Logf("rollover: the reopen waited on Lock/%s until the rollover committed", waitEvent)
		if err := tx.Commit(db.ctx); err != nil {
			t.Fatalf("commit rollover: %v", err)
		}
		a := <-done
		if a.code != http.StatusOK || a.body["generation_id"] != newGen || fmt.Sprint(a.body["reopened_reducer_ids"]) != fmt.Sprint([]any{newRow}) {
			t.Fatalf("reopen across a rollover = %d %s, want 200 on %s reopening [%s]", a.code, a.raw, newGen, newRow)
		}
		if got := reopenState(t, db, s.succWorkload); got != "succeeded/-/false/3" {
			t.Fatalf("superseded generation row = %q, want untouched", got)
		}
	})

	t.Run("lock timeout", func(t *testing.T) {
		s := reopenSeed(t, db, "ft", 0)
		failedBefore := replayMetric(t, h, "eshu_api_admin_mutation_lane_total", `operation="reopen"`, `result="failed"`)
		tx := begin(t)
		txExec(t, tx, `SELECT scope_id FROM ingestion_scopes WHERE scope_id = $1 FOR UPDATE`, s.scope)
		body := reopenRequest("ft-key", "workload_materialization", s.scope, nil)
		start := time.Now()
		a := replayPost(h, reopenPath, body)
		took := time.Since(start)
		if a.code != http.StatusInternalServerError || a.raw != `{"detail":"reopen failed","error":"Internal Server Error"}` {
			t.Fatalf("reopen behind a held scope row = %d %s, want core's 500", a.code, a.raw)
		}
		if took < 4500*time.Millisecond {
			t.Fatalf("answered after %s, want core's 5 s lock_timeout", took)
		}
		if got := replayLedger(t, db, "ft-key"); got != "in_progress" {
			t.Fatalf("ledger = %q, want in_progress", got)
		}
		if a := replayPost(h, reopenPath, body); a.code != http.StatusConflict {
			t.Fatalf("retry = %d %s, want 409 (key stranded in_progress)", a.code, a.raw)
		}
		_ = tx.Rollback(db.ctx)
		if got := reopenState(t, db, s.succWorkload); got != "succeeded/-/false/3" {
			t.Fatalf("row = %q, want unchanged", got)
		}
		if got := replayMetric(t, h, "eshu_api_admin_mutation_lane_total", `operation="reopen"`, `result="failed"`) - failedBefore; got != 1 {
			t.Fatalf("lane failed counter delta = %v, want 1", got)
		}
		t.Logf("lock timeout: 500 after %s", took.Round(time.Millisecond))
	})
}
