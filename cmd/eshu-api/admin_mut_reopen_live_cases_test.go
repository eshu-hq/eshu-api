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

// requireReopenLaneFailsClosed boots the lane with one piece wrong at a
// time. Every case keeps the lane off the database and off core: a local
// 503 (or, for a shared login, a refused boot), no row changed, no ledger
// row, no audit row, and the missing piece in the boot log.
func requireReopenLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "reopen_short",
		slices.Concat(withoutColumn(grants, "ingestion_scopes", coreserve.AdminMutationPrivilegeUpdate, "ingested_at"), probeRows))
	noProbe := db.createLoginRole(t, "reopen_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"fence unit revoked", db.roleDSN(short, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the reopen writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the reopen writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + retireAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + reopenWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := reopenSeed(t, db, fmt.Sprintf("rf%d", i), 0)
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, reopenLaneEnv(tc.writerDSN, tc.auditDSN))
			key := fmt.Sprintf("rf%d-key", i)
			a := replayPost(b.handler, reopenPath, reopenRequest(key, "workload_materialization", seed.scope, nil))
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := reopenState(t, db, seed.succWorkload); got != "succeeded/-/false/3" || replayLedger(t, db, key) != "" {
				t.Fatalf("a fail-closed boot touched the database: row %q, ledger %q", got, replayLedger(t, db, key))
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
		if _, _, err := tryBootRetireLane(t, core.URL, reopenLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireReopenLaneRevokedAfterBoot revokes one manifest unit after a
// passing boot probe, which the probe cannot see. Each request answers
// core's 500 with no role name or password in the body, no audit row is
// written, and the lane counter and the store error log carry the failure.
// A failure after the claim strands the key in_progress, so a retry answers
// 409; a failure in the resolve before the claim consumes nothing, so a
// retry answers the same 500.
func requireReopenLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	for _, tc := range []struct {
		name, revoke, domain, detail string
		wantLedger                   string
		wantRetry                    int
		// wantRow is the succeeded workload row afterwards; wantOpen the
		// intents reopened.
		wantRow  string
		wantOpen int
	}{
		// The reducer UPDATE is refused; the row stays succeeded.
		{
			"work item update", `REVOKE UPDATE (last_requeue_reason) ON fact_work_items FROM %s`, "workload_materialization",
			"reopen failed", "in_progress", http.StatusConflict, "succeeded/-/false/3", 0,
		},
		// The intent UPDATE is refused; both intents stay completed.
		{
			"intent update", `REVOKE UPDATE (reopened_at) ON shared_projection_intents FROM %s`, "repo_dependency",
			"reopen failed", "in_progress", http.StatusConflict, "succeeded/-/false/3", 0,
		},
		// The fence FOR UPDATE on the scope row is refused.
		{
			"scope fence", `REVOKE UPDATE (ingested_at) ON ingestion_scopes FROM %s`, "workload_materialization",
			"reopen failed", "in_progress", http.StatusConflict, "succeeded/-/false/3", 0,
		},
		// The reopen committed; only the ledger finalize is refused.
		{
			"ledger finalize", `REVOKE UPDATE (completed_at) ON admin_replay_requests FROM %s`, "workload_materialization",
			"reopen applied but recording its idempotency outcome failed", "in_progress", http.StatusConflict, "pending/admin_reopen/true/0", 0,
		},
		// The scope selector read before the claim is refused.
		{
			"scope selector", `REVOKE SELECT (source_key) ON ingestion_scopes FROM %s`, "workload_materialization",
			"reopen scope resolution failed", "", http.StatusInternalServerError, "succeeded/-/false/3", 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := db.createLoginRole(t, "reopen_rev", slices.Concat(grants, probeRows))
			core := screamingCore(t)
			defer core.Close()
			b, logs := bootRetireLane(t, core.URL, reopenLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
			seed := reopenSeed(t, db, "rv-"+strings.ReplaceAll(tc.name, " ", "-"), 0)
			before := db.auditReasons(t)
			db.exec(t, fmt.Sprintf(tc.revoke, writer.name))
			key := seed.scope + "-key"
			body := reopenRequest(key, tc.domain, seed.scope, nil)
			a := replayPost(b.handler, reopenPath, body)
			if want := `{"detail":"` + tc.detail + `","error":"Internal Server Error"}`; a.code != http.StatusInternalServerError || a.raw != want {
				t.Fatalf("after revoke = %d %s, want core's 500 %s", a.code, a.raw, want)
			}
			if strings.Contains(a.raw, writer.name) || strings.Contains(a.raw, writer.password) {
				t.Fatalf("500 body leaks the role: %s", a.raw)
			}
			if got := reopenState(t, db, seed.succWorkload); got != tc.wantRow {
				t.Fatalf("workload row = %q, want %q", got, tc.wantRow)
			}
			if got := reopenOpenIntents(t, db, seed.intents); got != tc.wantOpen {
				t.Fatalf("open intents = %d, want %d", got, tc.wantOpen)
			}
			if got := replayLedger(t, db, key); got != tc.wantLedger {
				t.Fatalf("ledger = %q, want %q", got, tc.wantLedger)
			}
			if a := replayPost(b.handler, reopenPath, body); a.code != tc.wantRetry {
				t.Fatalf("retry = %d %s, want %d", a.code, a.raw, tc.wantRetry)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a failed reopen appended audit rows: %v", delta)
			}
			wantFailed := 1.0
			if tc.wantRetry == http.StatusInternalServerError {
				wantFailed = 2
			}
			if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="reopen"`, `result="failed"`); got != wantFailed {
				t.Fatalf("lane failed counter = %v, want %v", got, wantFailed)
			}
			if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
				t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
			}
		})
	}
}

// requireReopenLaneContention runs two replicas (two independent boots,
// each with writer and audit pools of 4). First, 4 clients per replica
// with distinct keys drain 251 succeeded workload rows on one scope 10 at
// a time: reopens on one scope serialize on the scope row fence, every row
// has exactly one winner (counts sum to 251), nothing fails, the database
// records no deadlock, and every 200 appends one accepted audit row. Then
// one key posted 8 times across both replicas reopens its row once:
// exactly one fresh 200, and every other answer is the in-progress 409 or
// the completed duplicate 200.
func requireReopenLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	const (
		bulk           = 250
		clientsPerBoot = 4
	)
	core := screamingCore(t)
	defer core.Close()
	env := reopenLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[reopenWriterMaxConnsEnv] = "4"
	env[retireAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}
	seed := reopenSeed(t, db, "rc", bulk)
	rows := append([]string{seed.succWorkload}, seed.bulk...)
	before := db.auditReasons(t)
	deadlocksBefore := db.deadlocks(t)

	var (
		mu       sync.Mutex
		reopened int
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
				for n := 0; ; n++ {
					a := replayPost(h, reopenPath, reopenRequest(fmt.Sprintf("rc-%d-%d-%d", ri, ci, n),
						"workload_materialization", seed.scope, map[string]any{"limit": 10}))
					got := reopenNumber(a, "reopened_reducer_count")
					mu.Lock()
					answers++
					if a.code != http.StatusOK {
						failures = append(failures, fmt.Sprintf("%d %s", a.code, a.raw))
						mu.Unlock()
						return
					}
					reopened += got
					mu.Unlock()
					if got == 0 {
						return
					}
				}
			}()
		}
	}
	wg.Wait()
	wall := time.Since(start)
	if len(failures) > 0 {
		t.Fatalf("%d of %d concurrent reopens failed: %v", len(failures), answers, failures)
	}
	if reopened != len(rows) {
		t.Fatalf("counts sum to %d, want %d: a row had zero or two winners", reopened, len(rows))
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = ANY($1) AND status = 'pending' AND last_requeue_reason = 'admin_reopen'`, rows); got != len(rows) {
		t.Fatalf("reopened rows = %d, want %d", got, len(rows))
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if got := db.auditReasons(t)["reopen_accepted"] - before["reopen_accepted"]; got != answers {
		t.Fatalf("accepted audit rows = %d, want one per 200 (%d)", got, answers)
	}
	t.Logf("contention: %d rows reopened by %d requests over 2 replicas x %d clients in %s, 0 failures, 0 deadlocks",
		reopened, answers, clientsPerBoot, wall.Round(time.Millisecond))

	one := reopenSeed(t, db, "rk", 0)
	body := reopenRequest("rk-one", "workload_materialization", one.scope, nil)
	got := make([]replayAnswer, 8)
	var wg2 sync.WaitGroup
	for i := range got {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			got[i] = replayPost(replicas[i%2], reopenPath, body)
		}()
	}
	wg2.Wait()
	fresh, inProgress, dup := 0, 0, 0
	for _, a := range got {
		switch {
		case a.code == http.StatusOK && !a.duplicate() && reopenNumber(a, "reopened_reducer_count") == 1:
			fresh++
		case a.code == http.StatusOK && a.duplicate() && reopenNumber(a, "reopened_total_count") == 1:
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
	if got := reopenState(t, db, one.succWorkload); got != "pending/admin_reopen/true/0" {
		t.Fatalf("same key row = %q, want reopened once", got)
	}
	t.Logf("same key x8 over 2 replicas: fresh %d, in-progress 409 %d, duplicate 200 %d", fresh, inProgress, dup)
}
