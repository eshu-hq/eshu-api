// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// requireRetireLaneFailsClosed boots the lane with one piece wrong at a
// time. Every case keeps the lane off the database and off core: a local
// 503 (or, for a shared login, a refused boot), no row changed, and the
// missing piece in the boot log.
func requireRetireLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "retire_short",
		slices.Concat(withoutColumn(grants, "workflow_work_items", coreserve.AdminMutationPrivilegeUpdate, "last_failure_message"), probeRows))
	noProbe := db.createLoginRole(t, "retire_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"one manifest unit revoked", db.roleDSN(short, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the workflow_retire_unclaimed writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the workflow_retire_unclaimed writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + retireAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + retireWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := db.seed(t, "f"+string(rune('a'+i)), 3)
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, retireLaneEnv(tc.writerDSN, tc.auditDSN))
			body := `{"collector_kind":"git","collector_instance_id":"` + seed.gitInstance + `"}`
			code, answer := retirePost(b.handler, retirePath, "key", body)
			if code != http.StatusServiceUnavailable || !strings.Contains(answer, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", code, answer)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := db.statusCount(t, seed.gitRetirable, "pending"); got != 3 {
				t.Fatalf("pending rows after a fail-closed boot = %d, want 3", got)
			}
			if after := db.auditReasons(t); sum(after) != sum(before) {
				t.Fatalf("a fail-closed boot appended audit rows: before %v after %v", before, after)
			}
		})
	}
	t.Run("shared login refuses the boot", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		same := db.roleDSN(writer, "auto")
		if _, _, err := tryBootRetireLane(t, core.URL, retireLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireRetireLaneContention runs two replicas (two independent boots,
// each with writer and audit pools of 4) retiring one deconfigured
// instance's 250 never-claimed items with 4 concurrent clients each. Every
// row has exactly one winner (counts sum to the rows retired), nothing
// answers 5xx, the database records no deadlock, every 200 appends one
// audit row, and a committed reactivation then retires nothing.
func requireRetireLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	const (
		items          = 250
		clientsPerBoot = 4
	)
	core := screamingCore(t)
	defer core.Close()
	env := retireLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[retireWriterMaxConnsEnv] = "4"
	env[retireAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	seed := db.seed(t, "c", items)
	before := db.auditReasons(t)
	deadlocksBefore := db.deadlocks(t)
	body := `{"collector_kind":"git","collector_instance_id":"` + seed.gitInstance + `","operator_note":"contention"}`

	var (
		mu       sync.Mutex
		retired  int
		answers  int
		failures []string
		wg       sync.WaitGroup
	)
	for _, h := range []http.Handler{replicaA.handler, replicaB.handler} {
		for range clientsPerBoot {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					code, answer := retirePost(h, retirePath, "key", body)
					mu.Lock()
					answers++
					if code != http.StatusOK {
						failures = append(failures, answer)
						mu.Unlock()
						return
					}
					n := countOf(answer)
					retired += n
					mu.Unlock()
					if n == 0 {
						return
					}
				}
			}()
		}
	}
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("%d of %d concurrent retires failed: %v", len(failures), answers, failures)
	}
	if retired != items {
		t.Fatalf("counts sum to %d, want %d: a row had zero or two winners", retired, items)
	}
	if got := db.statusCount(t, seed.gitRetirable, "failed_terminal"); got != items {
		t.Fatalf("rows retired = %d, want %d", got, items)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if got := db.auditReasons(t)[reasonAccepted] - before[reasonAccepted]; got != answers {
		t.Fatalf("accepted audit rows = %d, want one per 200 (%d)", got, answers)
	}
	t.Logf("contention: %d rows retired by %d requests over 2 replicas x %d clients, 0 deadlocks", retired, answers, clientsPerBoot)

	// A reactivation that committed first: new pending items, then the
	// instance is configured again, so the retire refuses and changes none.
	fresh := []string{"c-fresh-1", "c-fresh-2", "c-fresh-3"}
	for _, id := range fresh {
		db.exec(t, `INSERT INTO workflow_work_items (work_item_id, run_id, collector_kind, collector_instance_id, source_system,
    scope_id, acceptance_unit_id, source_run_id, generation_id, status, attempt_count, created_at, updated_at)
VALUES ($1, 'c-run', 'git', $2, 'git', $1, $1, $1, $1, 'pending', 0, now(), now())`, id, seed.gitInstance)
	}
	db.exec(t, `UPDATE collector_instances SET enabled = TRUE, deactivated_at = NULL WHERE instance_id = $1`, seed.gitInstance)
	if code, answer := retirePost(replicaA.handler, retirePath, "key", body); code != http.StatusConflict {
		t.Fatalf("retire after a committed reactivation = %d %s, want 409", code, answer)
	}
	if got := db.statusCount(t, fresh, "pending"); got != len(fresh) {
		t.Fatalf("a reactivated instance lost %d pending items", len(fresh)-got)
	}
}

// countOf reads the count of a 200 retire answer, or -1.
func countOf(body string) int {
	i := strings.Index(body, `"count":`)
	if i < 0 {
		return -1
	}
	n := 0
	for _, r := range body[i+len(`"count":`):] {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
