// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// requireRRLaneResumeFenceInterrupt proves the L3(i) leg: a fence-stage
// interrupt (sequence USAGE revoked after boot, so the fence's
// active-pointer null fires the epoch trigger as a role that can no
// longer burn the epoch) fails the request with the tombstone open, a
// different key answers 409 Conflict with outcome "refused" while open
// (coreserve v0.9.0, eshu-hq/eshu#12148), and restoring the grant lets
// the same key resume to a completed duplicate with exactly one
// tombstone.
func requireRRLaneResumeFenceInterrupt(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	s := rrSeedRepo(t, db, "r1")
	before := db.auditReasons(t)
	db.exec(t, fmt.Sprintf(`REVOKE USAGE ON SEQUENCE container_image_identity_activation_epoch_seq FROM %s`, writer.name))
	// The re-grant runs on cleanup too, so an abort here cannot poison
	// the probe of a later leg's boot.
	t.Cleanup(func() {
		db.exec(t, fmt.Sprintf(`GRANT USAGE ON SEQUENCE container_image_identity_activation_epoch_seq TO %s`, writer.name))
	})
	interrupted := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if interrupted.code != http.StatusInternalServerError {
		t.Fatalf("fence interrupt = %d %s, want core's 500", interrupted.code, interrupted.raw)
	}
	if entry := rrEntry(t, interrupted); entry["outcome"] != "refused" {
		t.Fatalf("interrupted entry = %v, want refused (the fence error refuses before any purge)", entry)
	}
	state, _, _ := rrTombstone(t, db, s.repo)
	if state == "complete" {
		t.Fatalf("interrupted tombstone = %q, want an open row", state)
	}
	if n := rrTombstones(t, db, s.repo); n != 1 {
		t.Fatalf("tombstones after interrupt = %d, want exactly 1", n)
	}
	// Since coreserve v0.9.0 (#12148) and proven over boundederr in v0.9.5
	// (eshu-hq/eshu#11949), a different key while the tombstone is open
	// maps ErrRetirementAlreadyOpen cleanly to 409 Conflict with outcome
	// "refused", the designed detail, no boundederr leakage, and opens no
	// second row.
	clash := rrPost(b.handler, rrRequest([]string{s.scope}, "r1-other-key"))
	if clash.code != http.StatusConflict {
		t.Fatalf("different key while open = %d %s, want 409 Conflict", clash.code, clash.raw)
	}
	const wantConflictDetail = "repository retirement refused: a retirement is already open for this repository under a different idempotency key"
	if gotDetail, _ := clash.body["detail"].(string); gotDetail != wantConflictDetail {
		t.Fatalf("clash detail = %q, want %q (raw: %s)", gotDetail, wantConflictDetail, clash.raw)
	}
	if strings.Contains(clash.raw, "postgres store") {
		t.Fatalf("clash body leaked boundederr wrapper text: %s", clash.raw)
	}
	if entry := rrEntry(t, clash); entry["outcome"] != "refused" {
		t.Fatalf("clash entry = %v, want refused", entry)
	}
	if n := rrTombstones(t, db, s.repo); n != 1 {
		t.Fatalf("tombstones after clash = %d, want exactly 1: the failed mark opens nothing", n)
	}
	db.exec(t, fmt.Sprintf(`GRANT USAGE ON SEQUENCE container_image_identity_activation_epoch_seq TO %s`, writer.name))
	resumed := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if resumed.code != http.StatusAccepted {
		t.Fatalf("resume = %d %s, want 202", resumed.code, resumed.raw)
	}
	entry := rrEntry(t, resumed)
	if entry["outcome"] != "completed" || !resumed.duplicate() {
		t.Fatalf("resumed entry = %v duplicate=%v, want completed duplicate", entry, resumed.duplicate())
	}
	if n := rrTombstones(t, db, s.repo); n != 1 {
		t.Fatalf("tombstones after resume = %d, want exactly 1", n)
	}
	if n := db.count(t, `SELECT count(*) FROM ingestion_scopes WHERE scope_id = $1`, s.scope); n != 0 {
		t.Fatalf("scope survived the resume: %d rows", n)
	}
	if delta := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(delta, map[string]int{"repository_retire_accepted": 2, "repository_retire_refused": 2, "repository_retire_completed": 1}) {
		t.Fatalf("audit delta = %v, want accepted x2, refused x2, completed x1", delta)
	}
	t.Logf("resume/fence-interrupt: 500 refused while open, 409 refused on other key, completed duplicate after restore")
}

// requireRRLaneResumePurgeInterrupt proves the L3(ii) leg: a
// purge-stage interrupt (DELETE on content_files revoked after boot)
// fails the request with the tombstone open and the content rows still
// present, and restoring the grant lets the same key resume to the
// full L1 end state.
func requireRRLaneResumePurgeInterrupt(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	s := rrSeedRepo(t, db, "r2")
	db.exec(t, fmt.Sprintf(`REVOKE DELETE ON content_files FROM %s`, writer.name))
	t.Cleanup(func() {
		db.exec(t, fmt.Sprintf(`GRANT DELETE ON content_files TO %s`, writer.name))
	})
	interrupted := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if interrupted.code != http.StatusInternalServerError {
		t.Fatalf("purge interrupt = %d %s, want core's 500", interrupted.code, interrupted.raw)
	}
	if strings.Contains(interrupted.raw, writer.name) || strings.Contains(interrupted.raw, writer.password) {
		t.Fatalf("500 body leaks the role: %s", interrupted.raw)
	}
	if n := db.count(t, `SELECT count(*) FROM repository_retirements WHERE repo_id = $1 AND state = 'complete'`, s.repo); n != 0 {
		t.Fatalf("interrupted tombstone completed: %d rows", n)
	}
	if n := db.count(t, `SELECT count(*) FROM content_files WHERE repo_id = $1`, s.repo); n != 1 {
		t.Fatalf("content row = %d, want 1 still present after the failed purge tx rolled back", n)
	}
	db.exec(t, fmt.Sprintf(`GRANT DELETE ON content_files TO %s`, writer.name))
	resumed := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if resumed.code != http.StatusAccepted {
		t.Fatalf("resume = %d %s, want 202", resumed.code, resumed.raw)
	}
	entry := rrEntry(t, resumed)
	if entry["outcome"] != "completed" || !resumed.duplicate() {
		t.Fatalf("resumed entry = %v duplicate=%v, want completed duplicate", entry, resumed.duplicate())
	}
	if n := db.count(t, `SELECT count(*) FROM content_files WHERE repo_id = $1`, s.repo); n != 0 {
		t.Fatalf("content row survived the resume: %d rows", n)
	}
	if n := rrTombstones(t, db, s.repo); n != 1 {
		t.Fatalf("tombstones after resume = %d, want exactly 1", n)
	}
	t.Logf("resume/purge-interrupt: 500 with content intact, completed duplicate after restore")
}

// requireRRLaneResumeBlocked proves the L3(iii) leg: while the repo's
// infra derive advisory lock is held elsewhere, the purge answers 202
// blocked/derive_lock_busy with nothing purged; after release the same
// key completes. A scope row lock cannot be used here: the fence takes
// the scope locks blocking-first in the same request, ahead of the
// purge, so a held row lock stalls the fence instead of reaching the
// purge's NOWAIT gate. The derive locks are session-level and touch
// only the purge, so holding one reaches the designed exit.
func requireRRLaneResumeBlocked(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	s := rrSeedRepo(t, db, "r3")
	holder, err := db.admin.Acquire(db.ctx)
	if err != nil {
		t.Fatalf("acquire holder: %v", err)
	}
	defer holder.Release()
	if _, err := holder.Exec(db.ctx, `SELECT pg_advisory_lock(hashtextextended('infra_resource_entities:' || $1, 0))`, s.repo); err != nil {
		t.Fatalf("hold derive lock: %v", err)
	}
	blocked := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if blocked.code != http.StatusAccepted {
		t.Fatalf("locked purge = %d %s, want 202 blocked", blocked.code, blocked.raw)
	}
	entry := rrEntry(t, blocked)
	if entry["outcome"] != "blocked" || entry["blocked_reason"] != "derive_lock_busy" {
		t.Fatalf("blocked entry = %v, want blocked/derive_lock_busy", entry)
	}
	if n := db.count(t, `SELECT count(*) FROM content_files WHERE repo_id = $1`, s.repo); n != 1 {
		t.Fatalf("content row = %d, want 1 still present: a blocked purge writes nothing", n)
	}
	if _, err := holder.Exec(db.ctx, `SELECT pg_advisory_unlock(hashtextextended('infra_resource_entities:' || $1, 0))`, s.repo); err != nil {
		t.Fatalf("release derive lock: %v", err)
	}
	holder.Release()
	resumed := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if resumed.code != http.StatusAccepted {
		t.Fatalf("resume after unlock = %d %s, want 202", resumed.code, resumed.raw)
	}
	if entry := rrEntry(t, resumed); entry["outcome"] != "completed" {
		t.Fatalf("resumed entry = %v, want completed", entry)
	}
	t.Logf("resume/blocked: 202 blocked/derive_lock_busy, then completed after release")
}

// requireRRLaneResumeFenceHeld proves the contention fence-hold leg:
// while LOCK TABLE fact_work_items IN EXCLUSIVE MODE is held, a second
// repository's retirement answers gracefully (never a deadlock), and
// after release the same key converges.
func requireRRLaneResumeFenceHeld(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	before := db.deadlocks(t)
	s := rrSeedRepo(t, db, "r4")
	holder, err := db.admin.Acquire(db.ctx)
	if err != nil {
		t.Fatalf("acquire holder: %v", err)
	}
	defer holder.Release()
	if _, err := holder.Exec(db.ctx, `BEGIN`); err != nil {
		t.Fatalf("begin holder tx: %v", err)
	}
	if _, err := holder.Exec(db.ctx, `LOCK TABLE fact_work_items IN EXCLUSIVE MODE`); err != nil {
		t.Fatalf("hold fence lock: %v", err)
	}
	held := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if held.code == http.StatusAccepted {
		if entry := rrEntry(t, held); entry["outcome"] != "blocked" && entry["outcome"] != "completed" {
			t.Fatalf("held-fence entry = %v, want blocked or completed", entry)
		}
	} else if held.code != http.StatusConflict && held.code != http.StatusInternalServerError {
		t.Fatalf("held fence = %d %s, want a graceful 202/409/500, never a deadlock", held.code, held.raw)
	}
	if strings.Contains(held.raw, sqlStateDenied) || strings.Contains(held.raw, writer.name) {
		t.Fatalf("held-fence body leaks internals: %s", held.raw)
	}
	if _, err := holder.Exec(db.ctx, `ROLLBACK`); err != nil {
		t.Fatalf("release fence lock: %v", err)
	}
	holder.Release()
	resumed := rrPost(b.handler, rrRequest([]string{s.scope}, s.key))
	if resumed.code != http.StatusAccepted {
		t.Fatalf("resume after fence release = %d %s, want 202", resumed.code, resumed.raw)
	}
	if entry := rrEntry(t, resumed); entry["outcome"] != "completed" {
		t.Fatalf("resumed entry = %v, want completed", entry)
	}
	if d := db.deadlocks(t) - before; d != 0 {
		t.Fatalf("deadlocks during fence hold = %d, want 0", d)
	}
	t.Logf("resume/fence-held: graceful while held, completed after release, zero deadlocks")
}
