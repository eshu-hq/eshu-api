// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// requireDeadLetterLaneFailsClosed boots the lane with one piece wrong at a
// time. Every case keeps the lane off the database and off core: a local
// 503 (or, for a shared login, a refused boot), no row changed, no ledger
// row, no audit row, and the missing piece in the boot log.
func requireDeadLetterLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "dead_letter_short",
		slices.Concat(withoutColumn(grants, "fact_work_items", coreserve.AdminMutationPrivilegeUpdate, "failure_details"), probeRows))
	noProbe := db.createLoginRole(t, "dead_letter_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"one manifest unit revoked", db.roleDSN(short, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the dead_letter writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the dead_letter writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + deadLetterAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + deadLetterWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := deadLetterSeed(t, db, fmt.Sprintf("f%d", i), 0)
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, deadLetterLaneEnv(tc.writerDSN, tc.auditDSN))
			key := fmt.Sprintf("f%d-key", i)
			a := deadLetterPost(b.handler, deadLetterPath, key, map[string]any{"work_item_ids": []string{seed.redFailed}})
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := replayStatus(t, db, seed.redFailed); got != "failed" || replayLedger(t, db, key) != "" {
				t.Fatalf("a fail-closed boot touched the database: status %q, ledger %q", got, replayLedger(t, db, key))
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a fail-closed boot appended audit rows: %v", delta)
			}
		})
	}
	t.Run("shared login refuses the boot", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		same := db.roleDSN(writer, "auto")
		if _, _, err := tryBootRetireLane(t, core.URL, deadLetterLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireDeadLetterLaneRevokedAfterBoot revokes one manifest unit after a
// passing boot probe, which the probe cannot see. A failure before the
// mutation strands nothing and consumes nothing, so a retry answers the
// same 500; a failure after the mutation strands the key in_progress, so a
// retry answers 409. Every 500 carries core's fixed body with no role name
// or password, no audit row is written, and the lane counter and the store
// error log carry the failure.
func requireDeadLetterLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	for _, tc := range []struct {
		name, revoke, detail string
		// wantRow is the redFailed row afterwards; wantLedger the key's
		// ledger status ("" for no row); wantRetry the same-key retry code;
		// wantAudit the audit delta the whole case leaves (nil means none).
		wantRow    string
		wantLedger string
		wantRetry  int
		wantAudit  map[string]int
	}{
		// The claim committed before the dead-letter UPDATE, which is
		// refused; the row stays failed and the key strands in_progress,
		// so a retry answers 409.
		{
			"work item update", `REVOKE UPDATE (failure_details) ON fact_work_items FROM %s`,
			"dead-letter request failed", "failed/-/-/-/-", "in_progress", http.StatusConflict, nil,
		},
		// The dead-letter committed; only the ledger finalize is refused.
		// The key strands in_progress, so a retry answers 409.
		{
			"ledger finalize", `REVOKE UPDATE (completed_at) ON admin_replay_requests FROM %s`,
			"dead-letter applied but recording its idempotency outcome failed",
			"dead_letter/operator_dead_letter/-/live proof/failed", "in_progress", http.StatusConflict, nil,
		},
		// The ledger claim is refused before any mutation: keyless still
		// dead-letters, keyed 500s with no mutation and no ledger row, so
		// a retry answers the same 500. The keyless probe appends the one
		// accepted row the case leaves.
		{
			"ledger claim", `REVOKE INSERT (idempotency_key) ON admin_replay_requests FROM %s`,
			"dead-letter idempotency claim failed", "failed/-/-/-/-", "", http.StatusInternalServerError,
			map[string]int{"dead_letter_accepted": 1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := db.createLoginRole(t, "dead_letter_rev", slices.Concat(grants, probeRows))
			core := screamingCore(t)
			defer core.Close()
			b, logs := bootRetireLane(t, core.URL, deadLetterLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
			seed := deadLetterSeed(t, db, "rv-"+strings.ReplaceAll(tc.name, " ", "-"), 0)
			before := db.auditReasons(t)
			db.exec(t, fmt.Sprintf(tc.revoke, writer.name))
			key := seed.scope + "-key"
			keyed := map[string]any{"work_item_ids": []string{seed.redFailed}, "operator_note": "live proof"}
			if a := deadLetterPost(b.handler, deadLetterPath, key, keyed); a.code != http.StatusInternalServerError ||
				a.raw != `{"detail":"`+tc.detail+`","error":"Internal Server Error"}` {
				t.Fatalf("after revoke = %d %s, want core's 500 %q", a.code, a.raw, tc.detail)
			}
			if a := deadLetterPost(b.handler, deadLetterPath, key, keyed); a.code != tc.wantRetry {
				t.Fatalf("retry = %d %s, want %d", a.code, a.raw, tc.wantRetry)
			}
			if got := deadLetterRowState(t, db, seed.redFailed); got != tc.wantRow {
				t.Fatalf("row state = %q, want %q", got, tc.wantRow)
			}
			if got := replayLedger(t, db, key); got != tc.wantLedger {
				t.Fatalf("ledger = %q, want %q", got, tc.wantLedger)
			}
			// Keyless needs no ledger row, so it still dead-letters when
			// only the ledger grants are gone.
			if tc.name == "ledger claim" {
				if a := deadLetterPost(b.handler, deadLetterPath, "", map[string]any{"work_item_ids": []string{seed.redFailed}}); a.code != http.StatusOK || deadLetterCount(a) != 1 {
					t.Fatalf("keyless with the ledger revoked = %d %s, want 200 count 1", a.code, a.raw)
				}
			}
			if delta, want := replayAuditDelta(before, db.auditReasons(t)), tc.wantAudit; !replayAuditEqual(delta, want) {
				t.Fatalf("audit delta = %v, want %v", delta, want)
			}
			// One 500 for the mutation/finalize cases (plus their retry 409
			// or 500); the ledger-claim case adds the keyless 200, which is
			// not a failure.
			wantFailed := 1.0
			if tc.wantRetry == http.StatusInternalServerError {
				wantFailed = 2
			}
			if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="dead_letter"`, `result="failed"`); got != wantFailed {
				t.Fatalf("lane failed counter = %v, want %v", got, wantFailed)
			}
			if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
				t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
			}
		})
	}
}

// requireDeadLetterLaneContention runs two replicas (two independent boots,
// each with writer and audit pools of 4, deadlock_timeout widened as the
// README harness requires). First, 4 clients per replica with distinct keys
// dead-letter 200 failed reducer rows 10 at a time, then a keyless cohort
// over the same scope: dead-letter is state-convergent, so per-request
// counts may overlap (no per-request exclusivity is asserted); the final
// state must reconcile exactly (every row dead_letter with details
// untouched), nothing fails, and the database records no deadlock.
// The bulk phases carry no operator note: an empty note
// leaves failure_details untouched, while every note nests the whole prior
// details one level deeper with its escapes doubled, so repeated notes on
// the same hot rows grow superexponentially and strand keys with a 54000
// (measured in a probe: 213 bytes after the first nesting, 53 kB after
// the eighth). Notes under contention are asserted once, in the single-key
// phase below. Then one key posted 8 times across both replicas
// dead-letters its rows once: exactly one fresh 200, and every other answer
// is the in-progress 409 or the completed duplicate 200 with the note
// nested exactly once.
func requireDeadLetterLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	const (
		items          = 200
		clientsPerBoot = 4
	)
	core := screamingCore(t)
	defer core.Close()
	env := deadLetterLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[deadLetterWriterMaxConnsEnv] = "4"
	env[deadLetterAuditMaxConnsEnv] = "4"
	db.exec(t, fmt.Sprintf(`ALTER ROLE %s SET deadlock_timeout = '2s'`, writer.name))
	db.exec(t, fmt.Sprintf(`ALTER ROLE %s SET deadlock_timeout = '2s'`, audit.name))
	replicaA, logsA := bootRetireLane(t, core.URL, env)
	replicaB, logsB := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}
	defer func() {
		if t.Failed() {
			t.Logf("replica A logs:\n%s", logsA.String())
			t.Logf("replica B logs:\n%s", logsB.String())
		}
	}()
	seed := deadLetterSeed(t, db, "c", items)
	before := db.auditReasons(t)
	deadlocksBefore := db.deadlocks(t)

	var (
		mu       sync.Mutex
		requests int
		moved    int
		failures []string
		wg       sync.WaitGroup
	)
	for ri, h := range replicas {
		for ci := range clientsPerBoot {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := range 10 {
					a := deadLetterPost(h, deadLetterPath, fmt.Sprintf("c-%d-%d-%d", ri, ci, n), map[string]any{
						"scope_id": seed.scope, "stage": "reducer", "failure_class": "retry_exhausted", "limit": 250,
					})
					mu.Lock()
					requests++
					if a.code != http.StatusOK {
						failures = append(failures, fmt.Sprintf("%d %s", a.code, a.raw))
						mu.Unlock()
						return
					}
					moved += deadLetterCount(a)
					mu.Unlock()
				}
			}()
		}
	}
	// The keyless cohort: 8 concurrent keyless posts over the same scope.
	// Keyless duplicates both execute; convergence means the final state
	// still reconciles.
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := deadLetterPost(replicas[0], deadLetterPath, "", map[string]any{
				"scope_id": seed.scope, "stage": "reducer", "failure_class": "retry_exhausted", "limit": 250,
			})
			mu.Lock()
			requests++
			if a.code != http.StatusOK {
				failures = append(failures, fmt.Sprintf("%d %s", a.code, a.raw))
			} else {
				moved += deadLetterCount(a)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("%d of %d concurrent dead-letters failed: %v", len(failures), requests, failures)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = ANY($1) AND status = 'dead_letter'`, seed.bulk); got != items {
		t.Fatalf("dead-letter rows = %d, want %d", got, items)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = ANY($1) AND failure_details IS NOT NULL`, seed.bulk); got != 0 {
		t.Fatalf("failure_details written = %d rows, want 0: the noteless bulk phases must leave details untouched", got)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if got := db.auditReasons(t)["dead_letter_accepted"] - before["dead_letter_accepted"]; got != requests {
		t.Fatalf("accepted audit rows = %d, want one per 200 (%d)", got, requests)
	}
	t.Logf("contention: %d requests moved %d rows over 2 replicas x %d clients plus a keyless cohort, final dead_letter %d, 0 deadlocks, 0 failures",
		requests, moved, clientsPerBoot, items)

	one := deadLetterSeed(t, db, "k", 10)
	key := "k-one"
	note := "single key"
	// The scope selector also matches the seed's two non-bulk
	// retry_exhausted reducer rows alongside the 10 bulk rows.
	wantN := len(one.bulk) + 2
	got := make([]replayAnswer, 8)
	var wg2 sync.WaitGroup
	for i := range got {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			got[i] = deadLetterPost(replicas[i%2], deadLetterPath, key, map[string]any{
				"scope_id": one.scope, "stage": "reducer", "failure_class": "retry_exhausted", "operator_note": note,
			})
		}()
	}
	wg2.Wait()
	fresh, inProgress, dup := 0, 0, 0
	for _, a := range got {
		switch {
		case a.code == http.StatusOK && !a.duplicate() && deadLetterCount(a) == wantN:
			fresh++
		case a.code == http.StatusOK && a.duplicate() && deadLetterCount(a) == wantN:
			dup++
		case a.code == http.StatusConflict:
			inProgress++
		default:
			t.Fatalf("same key answer = %d %s, want a fresh 200, a duplicate 200, or the in-progress 409", a.code, a.raw)
		}
	}
	if fresh != 1 {
		t.Fatalf("same key fresh answers = %d (in progress %d, duplicate %d), want exactly 1", fresh, inProgress, dup)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND status = 'dead_letter'
AND failure_details::jsonb ->> 'operator_note' = $2
AND failure_details::jsonb #>> '{prior_failure,operator_note}' IS NULL`, one.scope, note); got != wantN {
		t.Fatalf("rows nested exactly once = %d, want %d: the key applied the mutation once", got, wantN)
	}
	t.Logf("same key x8 over 2 replicas: fresh %d, in-progress 409 %d, duplicate 200 %d", fresh, inProgress, dup)
}
