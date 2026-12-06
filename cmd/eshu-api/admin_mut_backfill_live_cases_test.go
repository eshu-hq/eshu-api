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
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// requireBackfillLaneFailsClosed boots the lane with one piece wrong at a
// time. Every case keeps the lane off the database and off core: a local
// 503 (or, for a shared login, a refused boot), no row changed, no ledger
// row, no audit row, and the missing piece in the boot log.
func requireBackfillLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "backfill_short",
		slices.Concat(withoutColumn(grants, "fact_backfill_requests", coreserve.AdminMutationPrivilegeInsert, "operator_note"), probeRows))
	noProbe := db.createLoginRole(t, "backfill_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"fence unit revoked", db.roleDSN(short, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the backfill writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the backfill writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + retireAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + backfillWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := backfillSeed(t, db, fmt.Sprintf("bf%d", i))
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, backfillLaneEnv(tc.writerDSN, tc.auditDSN))
			key := fmt.Sprintf("bf%d-key", i)
			a := backfillPost(b.handler, backfillPath, key, backfillRequest(seed.scope, seed.gen, "fail closed"))
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := backfillRows(t, db, seed.scope); got != 0 || replayLedger(t, db, key) != "" {
				t.Fatalf("a fail-closed boot touched the database: %d rows, ledger %q", got, replayLedger(t, db, key))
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
		if _, _, err := tryBootRetireLane(t, core.URL, backfillLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireBackfillLaneRevokedAfterBoot revokes one manifest unit after a
// passing boot probe, which the probe cannot see. Each request answers
// core's 500 with no role name or password in the body, no audit row is
// written, and the lane counter and the store error log carry the failure.
// Under coreserve v0.9.5 (#11778), keyed claim + insert runs in one
// transaction: a refused row INSERT rolls back the claim cleanly (empty
// ledger, retry 500), while a refused finalize after commit strands the
// key in_progress (retry 409).
func requireBackfillLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	for _, tc := range []struct {
		name, revoke, detail string
		// wantRows is the fact_backfill_requests row count for the seed
		// scope afterwards.
		wantRows      int
		wantLedger    string
		wantRetryCode int
		wantFailed    float64
	}{
		// The atomic claim+insert tx rolls back; no row and no ledger key remain.
		{
			"row insert", `REVOKE INSERT (operator_note) ON fact_backfill_requests FROM %s`,
			"backfill request failed", 0, "", http.StatusInternalServerError, 2,
		},
		// The backfill committed; only the ledger finalize is refused, stranding the key.
		{
			"ledger finalize", `REVOKE UPDATE (completed_at) ON admin_replay_requests FROM %s`,
			"backfill applied but recording its idempotency outcome failed", 1, "in_progress", http.StatusConflict, 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := db.createLoginRole(t, "backfill_rev", slices.Concat(grants, probeRows))
			core := screamingCore(t)
			defer core.Close()
			b, logs := bootRetireLane(t, core.URL, backfillLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
			seed := backfillSeed(t, db, "rv-"+strings.ReplaceAll(tc.name, " ", "-"))
			before := db.auditReasons(t)
			db.exec(t, fmt.Sprintf(tc.revoke, writer.name))
			key := seed.scope + "-key"
			body := backfillRequest(seed.scope, seed.gen, "live proof")
			a := backfillPost(b.handler, backfillPath, key, body)
			if want := backfillFailureBody(tc.detail); a.code != http.StatusInternalServerError || a.raw != want {
				t.Fatalf("after revoke = %d %s, want core's 500 %s", a.code, a.raw, want)
			}
			if strings.Contains(a.raw, writer.name) || strings.Contains(a.raw, writer.password) {
				t.Fatalf("500 body leaks the role: %s", a.raw)
			}
			if got := backfillRows(t, db, seed.scope); got != tc.wantRows {
				t.Fatalf("backfill rows = %d, want %d", got, tc.wantRows)
			}
			if got := replayLedger(t, db, key); got != tc.wantLedger {
				t.Fatalf("ledger = %q, want %q", got, tc.wantLedger)
			}
			if a := backfillPost(b.handler, backfillPath, key, body); a.code != tc.wantRetryCode {
				t.Fatalf("retry = %d %s, want %d", a.code, a.raw, tc.wantRetryCode)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a failed backfill appended audit rows: %v", delta)
			}
			if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="backfill"`, `result="failed"`); got != tc.wantFailed {
				t.Fatalf("lane failed counter = %v, want %v", got, tc.wantFailed)
			}
			if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
				t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
			}
		})
	}
}

// requireBackfillLaneContention runs two replicas (two independent boots,
// each with writer and audit pools of 4). First, 4 clients per replica post
// identical keyless requests: N posts record N rows, nothing fails, the
// database records no deadlock, and every 200 appends one accepted audit
// row. Then one key posted 8 times across both replicas records one row:
// exactly one fresh 200, and every other answer is the in-progress 409 or
// the completed duplicate 200.
func requireBackfillLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	const (
		clientsPerBoot = 4
		postsPerClient = 5
	)
	core := screamingCore(t)
	defer core.Close()
	env := backfillLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[backfillWriterMaxConnsEnv] = "4"
	env[retireAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}
	seed := backfillSeed(t, db, "rc")
	before := db.auditReasons(t)
	deadlocksBefore := db.deadlocks(t)

	want := 2 * clientsPerBoot * postsPerClient
	var (
		mu       sync.Mutex
		answers  int
		failures []string
		wg       sync.WaitGroup
	)
	start := time.Now()
	for ri, h := range replicas {
		for ci := range clientsPerBoot {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := range postsPerClient {
					a := backfillPost(h, backfillPath, "", backfillRequest(seed.scope, seed.gen, fmt.Sprintf("rc-%d-%d-%d", ri, ci, n)))
					mu.Lock()
					answers++
					if a.code != http.StatusOK || backfillID(a) == "" {
						failures = append(failures, fmt.Sprintf("%d %s", a.code, a.raw))
					}
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	wall := time.Since(start)
	if len(failures) > 0 {
		t.Fatalf("%d of %d concurrent keyless backfills failed: %v", len(failures), answers, failures)
	}
	if answers != want {
		t.Fatalf("answers = %d, want %d", answers, want)
	}
	if got := backfillRows(t, db, seed.scope); got != want {
		t.Fatalf("keyless rows = %d, want %d: identical POSTs record one row each", got, want)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if got := db.auditReasons(t)["backfill_accepted"] - before["backfill_accepted"]; got != answers {
		t.Fatalf("accepted audit rows = %d, want one per 200 (%d)", got, answers)
	}
	t.Logf("contention: %d keyless rows recorded by %d requests over 2 replicas x %d clients in %s, 0 failures, 0 deadlocks",
		want, answers, clientsPerBoot, wall.Round(time.Millisecond))

	one := backfillSeed(t, db, "rk")
	keyBody := backfillRequest(one.scope, one.gen, "live proof")
	got := make([]replayAnswer, 8)
	var wg2 sync.WaitGroup
	for i := range got {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			got[i] = backfillPost(replicas[i%2], backfillPath, "rk-one", keyBody)
		}()
	}
	wg2.Wait()
	fresh, inProgress, dup := 0, 0, 0
	for _, a := range got {
		switch {
		case a.code == http.StatusOK && !a.duplicate() && backfillID(a) != "":
			fresh++
		case a.code == http.StatusOK && a.duplicate():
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
	if got := backfillRows(t, db, one.scope); got != 1 {
		t.Fatalf("same key rows = %d, want 1", got)
	}
	t.Logf("same key x8 over 2 replicas: fresh %d, in-progress 409 %d, duplicate 200 %d", fresh, inProgress, dup)
}
