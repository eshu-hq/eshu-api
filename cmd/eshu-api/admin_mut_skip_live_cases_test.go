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

// requireSkipLaneFailsClosed boots the lane with one piece wrong at a
// time. Every case keeps the lane off the database and off core: a local
// 503 (or, for a shared login, a refused boot), no row changed, no ledger
// row, no audit row, and the missing piece in the boot log.
func requireSkipLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "skip_short",
		slices.Concat(withoutColumn(grants, "fact_work_items", coreserve.AdminMutationPrivilegeUpdate, "status"), probeRows))
	noProbe := db.createLoginRole(t, "skip_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"one manifest unit revoked", db.roleDSN(short, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the skip writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the skip writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + skipAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + skipWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := skipSeed(t, db, fmt.Sprintf("f%d", i), 0)
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, skipLaneEnv(tc.writerDSN, tc.auditDSN))
			key := fmt.Sprintf("f%d-key", i)
			a := skipPostKeyed(b.handler, skipPath, skipRequest(seed.scope), key)
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := skipStatus(t, db, seed.failedRed); got != "failed" || skipLedger(t, db, key) != "" {
				t.Fatalf("a fail-closed boot touched the database: status %q, ledger %q", got, skipLedger(t, db, key))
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
		if _, _, err := tryBootRetireLane(t, core.URL, skipLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireSkipLaneRevokedAfterBoot revokes one manifest unit after a
// passing boot probe, which the probe cannot see. The request answers
// core's 500 with no role name or password in the body, the key strands
// in_progress so a retry answers 409, no audit row is written, and the
// lane counter and the store error log carry the failure.
func requireSkipLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	for _, tc := range []struct {
		name, revoke, wantStatus string
	}{
		// The select-lock-update reads a column it can no longer read.
		{"work item select", `REVOKE SELECT (failure_class) ON fact_work_items FROM %s`, "failed"},
		// The dead-letter UPDATE is refused; the row stays failed.
		{"work item update", `REVOKE UPDATE (status) ON fact_work_items FROM %s`, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := db.createLoginRole(t, "skip_rev", slices.Concat(grants, probeRows))
			core := screamingCore(t)
			defer core.Close()
			b, logs := bootRetireLane(t, core.URL, skipLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
			seed := skipSeed(t, db, "rv-"+strings.ReplaceAll(tc.name, " ", "-"), 0)
			before := db.auditReasons(t)
			db.exec(t, fmt.Sprintf(tc.revoke, writer.name))
			key := seed.scope + "-key"
			body := skipRequest(seed.scope)
			a := skipPostKeyed(b.handler, skipPath, body, key)
			if a.code != http.StatusInternalServerError || !strings.Contains(a.raw, "skip request failed") {
				t.Fatalf("after revoke = %d %s, want core's 500 naming the skip failure", a.code, a.raw)
			}
			if strings.Contains(a.raw, writer.name) || strings.Contains(a.raw, writer.password) {
				t.Fatalf("500 body leaks the role: %s", a.raw)
			}
			if got := skipStatus(t, db, seed.failedRed); got != tc.wantStatus {
				t.Fatalf("row status = %q, want %q", got, tc.wantStatus)
			}
			if got := skipLedger(t, db, key); got != "in_progress" {
				t.Fatalf("ledger = %q, want in_progress", got)
			}
			if a := skipPostKeyed(b.handler, skipPath, body, key); a.code != http.StatusConflict {
				t.Fatalf("retry = %d %s, want 409 (key stranded in_progress)", a.code, a.raw)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a failed skip appended audit rows: %v", delta)
			}
			if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="skip"`, `result="failed"`); got != 1 {
				t.Fatalf("lane failed counter = %v, want 1", got)
			}
			if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
				t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
			}
		})
	}
}

// requireSkipLaneContention runs two replicas (two independent boots,
// each with writer and audit pools of 4). First, 4 clients per replica
// with distinct correlation ids drain 200 failed reducer rows keyless: a
// row has exactly one winner (no row is skipped twice, every row is
// skipped once), nothing fails, the database records no deadlock, and
// every 200 appends one accepted audit row with its own correlation id.
// Then one key posted 8 times across both replicas skips each row once:
// exactly one fresh 200, and every other answer is the in-progress 409
// or the completed duplicate 200.
func requireSkipLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	const (
		items          = 200
		clientsPerBoot = 4
	)
	core := screamingCore(t)
	defer core.Close()
	env := skipLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[skipWriterMaxConnsEnv] = "4"
	env[skipAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	replicas := []http.Handler{replicaA.handler, replicaB.handler}
	seed := skipSeed(t, db, "c", items)
	before := db.auditReasons(t)
	deadlocksBefore := db.deadlocks(t)

	var (
		mu       sync.Mutex
		skipped  int
		answers  int
		corrIDs  = map[string]int{}
		failures []string
		wg       sync.WaitGroup
	)
	for ri, h := range replicas {
		for ci := range clientsPerBoot {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := 0; ; n++ {
					corr := fmt.Sprintf("c-%d-%d-%d", ri, ci, n)
					a := skipPostCorrelated(h, skipPath, skipRequest(seed.scope), corr)
					mu.Lock()
					answers++
					corrIDs[corr]++
					if a.code != http.StatusOK {
						failures = append(failures, fmt.Sprintf("%d %s", a.code, a.raw))
						mu.Unlock()
						return
					}
					skipped += a.count()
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
		t.Fatalf("%d of %d concurrent skips failed: %v", len(failures), answers, failures)
	}
	if skipped != items+len(seed.skipEligible()) {
		t.Fatalf("counts sum to %d, want %d: a row had zero or two winners", skipped, items+len(seed.skipEligible()))
	}
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = ANY($1) AND status = 'dead_letter'`, append(slices.Clone(seed.bulk), seed.skipEligible()...)); got != items+len(seed.skipEligible()) {
		t.Fatalf("dead-lettered rows = %d, want %d", got, items+len(seed.skipEligible()))
	}
	if got := skipStatus(t, db, seed.claimed); got != "claimed" {
		t.Fatalf("contention skipped the claimed row: %q", got)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if got := db.auditReasons(t)["skip_accepted"] - before["skip_accepted"]; got != answers {
		t.Fatalf("accepted audit rows = %d, want one per 200 (%d)", got, answers)
	}
	for corr, n := range corrIDs {
		if n != 1 {
			t.Fatalf("correlation id %q sent %d requests, want distinct ids per request", corr, n)
		}
	}
	t.Logf("contention: %d rows skipped by %d requests over 2 replicas x %d clients, 0 deadlocks", skipped, answers, clientsPerBoot)

	one := skipSeed(t, db, "k", 20)
	body := skipRequest(one.scope)
	got := make([]skipAnswer, 8)
	var wg2 sync.WaitGroup
	for i := range got {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			got[i] = skipPostKeyed(replicas[i%2], skipPath, body, "k-one")
		}()
	}
	wg2.Wait()
	fresh, inProgress, dup := 0, 0, 0
	for _, a := range got {
		switch {
		case a.code == http.StatusOK && !a.duplicate() && a.count() == 20+len(one.skipEligible()):
			fresh++
		case a.code == http.StatusOK && a.duplicate() && a.count() == 20+len(one.skipEligible()):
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
	if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = ANY($1) AND status = 'dead_letter'`, append(slices.Clone(one.bulk), one.skipEligible()...)); got != 20+len(one.skipEligible()) {
		t.Fatalf("same key left rows unskipped: %d dead-lettered", got)
	}
	t.Logf("same key x8 over 2 replicas: fresh %d, in-progress 409 %d, duplicate 200 %d", fresh, inProgress, dup)
}
