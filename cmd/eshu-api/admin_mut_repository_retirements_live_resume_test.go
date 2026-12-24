// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// requireRRLaneResumeFenceInterrupt proves the L3 leg: a fence-stage
// interrupt (sequence USAGE revoked after boot, so the fence's
// active-pointer null fires the epoch trigger as a role that can no
// longer burn the epoch) fails the request with the tombstone open and
// unfenced, a different key answers 409 Conflict with outcome "refused"
// while open (coreserve v0.9.0, eshu-hq/eshu#12148), and restoring the
// grant lets the same key resume to a retiring duplicate with exactly
// one fenced tombstone and all seeded rows intact.
func requireRRLaneResumeFenceInterrupt(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	b, _ := bootRetireLane(t, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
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
		t.Fatalf("interrupted entry = %v, want refused (the fence error refuses the handoff)", entry)
	}
	state, phase, fenced, _ := rrTombstone(t, db, s.repo)
	if state != "pending" || phase != "fenced" || fenced {
		t.Fatalf("interrupted tombstone = %q/%q fenced=%v, want pending/fenced unfenced", state, phase, fenced)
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
	if gotDetail, _ := clash.body["detail"].(string); gotDetail != rrDetailConflict {
		t.Fatalf("clash detail = %q, want %q (raw: %s)", gotDetail, rrDetailConflict, clash.raw)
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
	if entry["outcome"] != "retiring" || !resumed.duplicate() {
		t.Fatalf("resumed entry = %v duplicate=%v, want retiring duplicate", entry, resumed.duplicate())
	}
	rrRequireFencedRetiring(t, db, s)
	if delta := replayAuditDelta(before, db.auditReasons(t)); !replayAuditEqual(delta, map[string]int{"repository_retire_accepted": 2, "repository_retire_refused": 2, "repository_retire_retiring": 1}) {
		t.Fatalf("audit delta = %v, want accepted x2, refused x2, retiring x1", delta)
	}
	t.Logf("resume/fence-interrupt: 500 refused while open, 409 refused on other key, retiring duplicate after restore")
}

// requireRRLaneResumeFenceHeld proves the contention fence-hold leg:
// while LOCK TABLE fact_work_items IN EXCLUSIVE MODE is held, a second
// repository's retirement answers gracefully (never a deadlock), and
// after release the same key converges to retiring.
func requireRRLaneResumeFenceHeld(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	b, _ := bootRetireLane(t, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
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
		if entry := rrEntry(t, held); entry["outcome"] != "retiring" {
			t.Fatalf("held-fence entry = %v, want retiring", entry)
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
	if entry := rrEntry(t, resumed); entry["outcome"] != "retiring" {
		t.Fatalf("resumed entry = %v, want retiring", entry)
	}
	rrRequireFencedRetiring(t, db, s)
	if d := db.deadlocks(t) - before; d != 0 {
		t.Fatalf("deadlocks during fence hold = %d, want 0", d)
	}
	t.Logf("resume/fence-held: graceful while held, retiring after release, zero deadlocks")
}
