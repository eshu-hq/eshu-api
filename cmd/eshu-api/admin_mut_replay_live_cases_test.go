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

// requireReplayLaneFailsClosed boots the lane with one piece wrong at a
// time. Every case keeps the lane off the database and off core: a local
// 503 (or, for a shared login, a refused boot), no row changed, no ledger
// row, no audit row, and the missing piece in the boot log.
func requireReplayLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "replay_short",
		slices.Concat(withoutColumn(grants, "fact_work_items", coreserve.AdminMutationPrivilegeUpdate, "last_requeue_reason"), probeRows))
	noProbe := db.createLoginRole(t, "replay_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"one manifest unit revoked", db.roleDSN(short, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the replay writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the replay writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + replayAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + replayWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := replaySeed(t, db, fmt.Sprintf("f%d", i), 0)
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, replayLaneEnv(tc.writerDSN, tc.auditDSN))
			key := fmt.Sprintf("f%d-key", i)
			a := replayPost(b.handler, replayPath, replayRequest(key, map[string]any{"work_item_ids": []string{seed.redFailed}}))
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
		if _, _, err := tryBootRetireLane(t, core.URL, replayLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireReplayLaneRevokedAfterBoot revokes one manifest unit after a
// passing boot probe, which the probe cannot see. The request answers
// core's 500 with no role name or password in the body, the key strands
// in_progress so a retry answers 409, no audit row is written, and the
// lane counter and the store error log carry the failure.
func requireReplayLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	for _, tc := range []struct {
		name, revoke, wantStatus string
		wantEvents               int
	}{
		// The requeue UPDATE committed; the event INSERT is refused.
		{"event insert", `REVOKE INSERT (operator_note) ON fact_replay_events FROM %s`, "pending", 0},
		// The requeue UPDATE is refused; the row stays terminal.
		{"work item update", `REVOKE UPDATE (last_requeue_reason) ON fact_work_items FROM %s`, "failed", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := db.createLoginRole(t, "replay_rev", slices.Concat(grants, probeRows))
			core := screamingCore(t)
			defer core.Close()
			b, logs := bootRetireLane(t, core.URL, replayLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
			seed := replaySeed(t, db, "rv-"+strings.ReplaceAll(tc.name, " ", "-"), 0)
			before := db.auditReasons(t)
			db.exec(t, fmt.Sprintf(tc.revoke, writer.name))
			key := seed.scope + "-key"
			body := replayRequest(key, map[string]any{"work_item_ids": []string{seed.redFailed}})
			a := replayPost(b.handler, replayPath, body)
			if a.code != http.StatusInternalServerError || a.raw != `{"detail":"replay failed","error":"Internal Server Error"}` {
				t.Fatalf("after revoke = %d %s, want core's 500", a.code, a.raw)
			}
			if strings.Contains(a.raw, writer.name) || strings.Contains(a.raw, writer.password) {
				t.Fatalf("500 body leaks the role: %s", a.raw)
			}
			if got := replayStatus(t, db, seed.redFailed); got != tc.wantStatus {
				t.Fatalf("row status = %q, want %q", got, tc.wantStatus)
			}
			if got := replayEvents(t, db, seed.redFailed); got != tc.wantEvents {
				t.Fatalf("replay events = %d, want %d", got, tc.wantEvents)
			}
			if got := replayLedger(t, db, key); got != "in_progress" {
				t.Fatalf("ledger = %q, want in_progress", got)
			}
			if a := replayPost(b.handler, replayPath, body); a.code != http.StatusConflict {
				t.Fatalf("retry = %d %s, want 409 (key stranded in_progress)", a.code, a.raw)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a failed replay appended audit rows: %v", delta)
			}
			if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="replay"`, `result="failed"`); got != 1 {
				t.Fatalf("lane failed counter = %v, want 1", got)
			}
			if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
				t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
			}
		})
	}
}

// requireReplayLaneContention runs two replicas (two independent boots,
// each with writer and audit pools of 4). First, 4 clients per replica
// with distinct keys drain 250 dead-lettered reducer rows 10 at a time:
// every row has exactly one winner (counts sum to 250, one event per row),
// nothing fails, the database records no deadlock, and every 200 appends
// one accepted audit row. Then one key posted 8 times across both replicas
// replays each row once: exactly one fresh 200, and every other answer is
// the in-progress 409 or the completed duplicate 200.
func requireReplayLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	const (
		items          = 250
		clientsPerBoot = 4
	)
	core := screamingCore(t)
	defer core.Close()
	env := replayLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[replayWriterMaxConnsEnv] = "4"
	env[replayAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}
	seed := replaySeed(t, db, "c", items)
	before := db.auditReasons(t)
	deadlocksBefore := db.deadlocks(t)

	var (
		mu       sync.Mutex
		replayed int
		answers  int
		failures []string
		wg       sync.WaitGroup
	)
	for ri, h := range replicas {
		for ci := range clientsPerBoot {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := 0; ; n++ {
					a := replayPost(h, replayPath, replayRequest(fmt.Sprintf("c-%d-%d-%d", ri, ci, n), map[string]any{
						"scope_id": seed.scope, "stage": "reducer", "failure_class": "retry_exhausted", "limit": 10,
					}))
					mu.Lock()
					answers++
					if a.code != http.StatusOK {
						failures = append(failures, fmt.Sprintf("%d %s", a.code, a.raw))
						mu.Unlock()
						return
					}
					replayed += a.count()
					mu.Unlock()
					if a.count() == 0 {
						return
					}
				}
			}()
		}
	}
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("%d of %d concurrent replays failed: %v", len(failures), answers, failures)
	}
	if replayed != items {
		t.Fatalf("counts sum to %d, want %d: a row had zero or two winners", replayed, items)
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = ANY($1) AND status = 'pending'`, seed.bulk); got != items {
		t.Fatalf("pending rows = %d, want %d", got, items)
	}
	events := replayEvents(t, db, seed.bulk...)
	distinct := db.count(t, `SELECT count(DISTINCT work_item_id) FROM fact_replay_events WHERE work_item_id = ANY($1)`, seed.bulk)
	if events != items || distinct != items {
		t.Fatalf("replay events = %d over %d rows, want one per row (%d)", events, distinct, items)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if got := db.auditReasons(t)["replay_accepted"] - before["replay_accepted"]; got != answers {
		t.Fatalf("accepted audit rows = %d, want one per 200 (%d)", got, answers)
	}
	t.Logf("contention: %d rows replayed by %d requests over 2 replicas x %d clients, 0 deadlocks", replayed, answers, clientsPerBoot)

	one := replaySeed(t, db, "k", 20)
	body := replayRequest("k-one", map[string]any{"scope_id": one.scope, "stage": "reducer", "failure_class": "retry_exhausted"})
	got := make([]replayAnswer, 8)
	var wg2 sync.WaitGroup
	for i := range got {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			got[i] = replayPost(replicas[i%2], replayPath, body)
		}()
	}
	wg2.Wait()
	fresh, inProgress, dup := 0, 0, 0
	for _, a := range got {
		switch {
		case a.code == http.StatusOK && !a.duplicate() && a.count() == 20:
			fresh++
		case a.code == http.StatusOK && a.duplicate() && a.count() == 20:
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
	if got := replayEvents(t, db, one.bulk...); got != 20 {
		t.Fatalf("same key replay events = %d, want one per row (20)", got)
	}
	t.Logf("same key x8 over 2 replicas: fresh %d, in-progress 409 %d, duplicate 200 %d", fresh, inProgress, dup)
}
