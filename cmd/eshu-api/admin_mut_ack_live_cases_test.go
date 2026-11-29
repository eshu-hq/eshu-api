// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// ackTarget is one seeded terminal failure: an enabled security_alert
// instance, a scope, and its failed_terminal work item.
type ackTarget struct {
	instance, scope, item string
}

// body is an acknowledge request for t with reason and key; an empty
// field is omitted.
func (t ackTarget) body(reason, key string) string {
	return ackBodyFor(t.instance, t.scope, reason, key)
}

func ackBodyFor(instance, scope, reason, key string) string {
	parts := []string{`"collector_kind":"security_alert"`, fmt.Sprintf(`"instance_id":%q`, instance), fmt.Sprintf(`"scope_id":%q`, scope)}
	if reason != "" {
		parts = append(parts, fmt.Sprintf(`"reason":%q`, reason))
	}
	if key != "" {
		parts = append(parts, fmt.Sprintf(`"idempotency_key":%q`, key))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// ackSeed plants one enabled security_alert instance and one
// failed_terminal work item age old, the shapes of coreserve v0.3.0's own
// seedCollectorFailure (collector_failure_postgres_test.go). With current
// the instance carries the migration 367 projection and the seed fails
// unless projection_current is TRUE; without it the four projection columns
// are left out and the seed fails unless projection_current is FALSE.
func ackSeed(t *testing.T, db *retireLiveDB, prefix string, current bool, age time.Duration) ackTarget {
	t.Helper()
	a := ackTarget{instance: prefix + "-instance", scope: prefix + "-scope", item: prefix + "-item"}
	run := prefix + "-run"
	now := time.Now().UTC()
	const config = `{"scan_interval": "15m"}`
	db.exec(t, `INSERT INTO workflow_runs (run_id, trigger_kind, status, created_at, updated_at) VALUES ($1, 'schedule', 'running', $2, $2)`, run, now)
	if current {
		db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, configuration, last_observed_at,
    created_at, updated_at, extension_hosted, scan_interval_ns, projection_version, projection_source_sha256)
VALUES ($1, 'security_alert', 'continuous', TRUE, $2::jsonb, $3, $3, $3, FALSE, $4, 1, collector_instance_configuration_sha256($2::jsonb))`,
			a.instance, config, now, int64(15*time.Minute))
	} else {
		db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, configuration, last_observed_at, created_at, updated_at)
VALUES ($1, 'security_alert', 'continuous', TRUE, $2::jsonb, $3, $3, $3)`, a.instance, config, now)
	}
	var got bool
	if err := db.admin.QueryRow(db.ctx, `SELECT COALESCE(projection_current, FALSE) FROM collector_instances WHERE instance_id = $1`, a.instance).Scan(&got); err != nil {
		t.Fatalf("read projection_current: %v", err)
	}
	if got != current {
		t.Fatalf("seeded %s projection_current = %v, want %v: the migration 367 fixture no longer matches the pinned core", a.instance, got, current)
	}
	at := now.Add(-age)
	db.exec(t, `INSERT INTO workflow_work_items (work_item_id, run_id, collector_kind, collector_instance_id, scope_id,
    generation_id, status, last_failure_class, last_failure_operation, last_failure_message, created_at, updated_at)
VALUES ($1, $2, 'security_alert', $3, $4, $1, 'failed_terminal', 'auth_denied', 'list_org_alerts', $5, $6, $6)`,
		a.item, run, a.instance, a.scope, ackLiveFailureMessage, at)
	return a
}

// ackDelta renders the audit rows appended between two auditReasons reads
// as sorted "reason:+n" terms, "" when none.
func ackDelta(before, after map[string]int) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(after)) {
		if d := after[k] - before[k]; d != 0 {
			parts = append(parts, fmt.Sprintf("%s:%+d", k, d))
		}
	}
	return strings.Join(parts, " ")
}

// requireAckLaneDenied runs statements outside both manifests directly as
// each role, after positive controls on granted columns.
func requireAckLaneDenied(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	for _, stmt := range []string{
		`SELECT status, scope_id FROM workflow_work_items LIMIT 1`,
		`SELECT reason, actor_id_hash FROM collector_terminal_failure_acknowledgements LIMIT 1`,
	} {
		if got := db.sqlStateAs(t, writer, stmt); got != "" {
			t.Fatalf("positive control: writer %q = SQLSTATE %q", stmt, got)
		}
	}
	for _, stmt := range []string{
		`SELECT configuration FROM collector_instances`,
		`SELECT projection_source_sha256 FROM collector_instances`,
		`SELECT projection_version FROM collector_instances`,
		`UPDATE collector_instances SET enabled = FALSE`,
		`SELECT last_failure_message FROM workflow_work_items`,
		`SELECT last_failure_status_code FROM workflow_work_items`,
		`SELECT * FROM workflow_work_items`,
		`UPDATE workflow_work_items SET status = 'pending'`,
		`DELETE FROM collector_terminal_failure_acknowledgements`,
		`UPDATE collector_terminal_failure_acknowledgements SET scope_id = 'x'`,
		`DELETE FROM admin_replay_requests`,
		`SELECT created_at FROM admin_replay_requests`,
		`SELECT completed_at FROM admin_replay_requests`,
		`UPDATE admin_replay_requests SET request_fingerprint = 'x'`,
		`SELECT work_item_id FROM fact_work_items LIMIT 1`,
		`UPDATE fact_work_items SET status = 'pending'`,
		`SELECT event_id FROM governance_audit_events`,
		`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
	} {
		if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
			t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
	for _, stmt := range []string{
		`SELECT work_item_id FROM collector_terminal_failure_acknowledgements`,
		`SELECT idempotency_key FROM admin_replay_requests`,
		`INSERT INTO admin_replay_requests (idempotency_key, request_fingerprint, status, created_at) VALUES ('a', 'b', 'in_progress', now())`,
		`SELECT instance_id FROM collector_instances`,
		`SELECT work_item_id FROM workflow_work_items`,
	} {
		if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
			t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
}

// requireAckLaneFailsClosed boots the lane with one piece wrong at a time.
// Every case keeps the lane off the database and off core: a local 503
// (or, for a shared login, a refused boot), no acknowledgement or ledger
// row, no audit row, and the missing piece in the boot log.
func requireAckLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	noLedgerUpdate := db.createLoginRole(t, "ack_short",
		slices.Concat(withoutColumn(grants, "admin_replay_requests", coreserve.AdminMutationPrivilegeUpdate, "completed_at"), probeRows))
	noAckSelect := db.createLoginRole(t, "ack_short2",
		slices.Concat(withoutColumn(grants, "collector_terminal_failure_acknowledgements", coreserve.AdminMutationPrivilegeSelect, "reason"), probeRows))
	noProbe := db.createLoginRole(t, "ack_noprobe", coreserve.GovernanceAuditAppendGrants())
	const incompatibleOne = "schema probe for the collector_failures_acknowledge writer role: incompatible (privilege_missing=1)"
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{"ledger UPDATE unit revoked", db.roleDSN(noLedgerUpdate, "auto"), db.roleDSN(audit, "auto"), incompatibleOne},
		{"acknowledgement SELECT unit revoked", db.roleDSN(noAckSelect, "auto"), db.roleDSN(audit, "auto"), incompatibleOne},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the collector_failures_acknowledge writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible (privilege_missing=3, ledger_unread)",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + retireAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + ackWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			target := ackSeed(t, db, fmt.Sprintf("fc%d", i), true, 5*time.Minute)
			key := fmt.Sprintf("fc%d-key", i)
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, ackLiveEnv(tc.writerDSN, tc.auditDSN))
			code, answer := retirePost(b.handler, ackPath, "key", target.body("fail closed", key))
			if code != http.StatusServiceUnavailable || !strings.Contains(answer, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", code, answer)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if n := db.count(t, `SELECT count(*) FROM collector_terminal_failure_acknowledgements WHERE collector_instance_id = $1`, target.instance); n != 0 {
				t.Fatalf("a fail-closed boot wrote %d acknowledgement rows", n)
			}
			if n := db.count(t, `SELECT count(*) FROM admin_replay_requests WHERE idempotency_key = $1`, key); n != 0 {
				t.Fatalf("a fail-closed boot claimed the key")
			}
			if d := ackDelta(before, db.auditReasons(t)); d != "" {
				t.Fatalf("a fail-closed boot appended audit rows: %s", d)
			}
		})
	}
	t.Run("shared login refuses the boot", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		same := db.roleDSN(writer, "auto")
		if _, _, err := tryBootRetireLane(t, core.URL, ackLiveEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireAckLaneContention runs two replicas (two independent boots, each
// with writer and audit pools of 4) with 4 clients each against one
// seeded failure: first one idempotency key from all 8 clients, then two
// batches of 8 distinct keys while a fixture writer (not core's failure
// writer) keeps updating the scope's workflow_work_items rows. Nothing answers 5xx and
// the database records no deadlock in either run.
func requireAckLaneContention(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	env := ackLiveEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
	env[ackWriterMaxConnsEnv] = "4"
	env[retireAuditMaxConnsEnv] = "4"
	replicaA, _ := bootRetireLane(t, core.URL, env)
	replicaB, _ := bootRetireLane(t, core.URL, env)
	target := ackSeed(t, db, "cn", true, 5*time.Minute)
	deadlocksBefore := db.deadlocks(t)

	run := func(keyFor func(i int) string) map[string]int {
		var (
			mu  sync.Mutex
			wg  sync.WaitGroup
			out = map[string]int{}
			n   int
		)
		for _, h := range []http.Handler{replicaA.handler, replicaB.handler} {
			for range 4 {
				n++
				i := n
				wg.Add(1)
				go func() {
					defer wg.Done()
					code, answer := retirePost(h, ackPath, "key", target.body(fmt.Sprintf("contention %d", i), keyFor(i)))
					label := fmt.Sprintf("%d %s", code, answer)
					switch {
					case code == http.StatusOK && strings.Contains(answer, `"status":"acknowledged"`):
						label = "acknowledged"
					case code == http.StatusOK && strings.Contains(answer, `"status":"duplicate"`):
						label = "duplicate"
					case code == http.StatusConflict && strings.Contains(answer, "already in progress"):
						label = "in_progress"
					}
					mu.Lock()
					out[label]++
					mu.Unlock()
				}()
			}
		}
		wg.Wait()
		return out
	}

	before := db.auditReasons(t)
	same := run(func(int) string { return "cn-same" })
	if same["acknowledged"] != 1 || same["acknowledged"]+same["duplicate"]+same["in_progress"] != 8 {
		t.Fatalf("same key x8 = %v, want exactly one acknowledged and the rest duplicate or in progress", same)
	}
	after := db.auditReasons(t)
	if after["ack_recorded"]-before["ack_recorded"] != 1 || after["ack_idempotent_replay"]-before["ack_idempotent_replay"] != same["duplicate"] {
		t.Fatalf("same key audit = %s, want ack_recorded +1 and one replay row per duplicate (%d)", ackDelta(before, after), same["duplicate"])
	}

	// The fixture writer holds the scope's row locks for 20 ms per
	// transaction and signals each time it holds them. The distinct-key
	// batch runs twice, each batch started only after a lock window the
	// writer opened after the previous batch finished, so the requests
	// overlap two separate held locks. A final window opens before the
	// writer is stopped, and a window always commits, so at least two fixture
	// writes commit without any sleep in the assertions.
	var stop atomic.Bool
	var fixtureWrites atomic.Int64
	t.Cleanup(func() { stop.Store(true) })
	windows := make(chan struct{}, 1024)
	fixtureDone := make(chan error, 1)
	go func() {
		fixtureDone <- func() error {
			for first := true; first || !stop.Load(); first = false {
				tx, err := db.admin.Begin(context.Background())
				if err != nil {
					return err
				}
				if _, err := tx.Exec(context.Background(), `UPDATE workflow_work_items SET last_failure_message = $2 WHERE scope_id = $1`,
					target.scope, fmt.Sprintf("fixture writer %d", fixtureWrites.Load())); err != nil {
					_ = tx.Rollback(context.Background())
					return err
				}
				select {
				case windows <- struct{}{}:
				default:
				}
				if _, err := tx.Exec(context.Background(), `SELECT pg_sleep(0.02)`); err != nil {
					_ = tx.Rollback(context.Background())
					return err
				}
				if err := tx.Commit(context.Background()); err != nil {
					return err
				}
				fixtureWrites.Add(1)
			}
			return nil
		}()
	}()
	// freshWindow returns once the writer holds a lock window that opened
	// after the call began, so the batch that follows starts under a lock.
	freshWindow := func() {
		for drained := false; !drained; {
			select {
			case <-windows:
			default:
				drained = true
			}
		}
		select {
		case <-windows:
		case err := <-fixtureDone:
			t.Fatalf("fixture writer: %v", err)
		}
	}
	before = db.auditReasons(t)
	var distinct [2]map[string]int
	for batch := range distinct {
		freshWindow()
		distinct[batch] = run(func(i int) string { return fmt.Sprintf("cn-distinct-%d-%d", batch, i) })
	}
	freshWindow()
	stop.Store(true)
	if err := <-fixtureDone; err != nil {
		t.Fatalf("fixture writer: %v", err)
	}
	for batch, got := range distinct {
		if got["acknowledged"] != 8 {
			t.Fatalf("distinct keys batch %d x8 = %v, want 8 acknowledged", batch, got)
		}
	}
	if d := db.auditReasons(t)["ack_recorded"] - before["ack_recorded"]; d != 16 {
		t.Fatalf("distinct keys ack_recorded = +%d, want +16", d)
	}
	if n := db.count(t, `SELECT count(*) FROM collector_terminal_failure_acknowledgements WHERE collector_instance_id = $1`, target.instance); n != 1 {
		t.Fatalf("acknowledgement rows = %d, want 1 (last writer wins)", n)
	}
	if n := db.count(t, `SELECT count(*) FROM admin_replay_requests WHERE idempotency_key LIKE 'cn-%' AND status <> 'completed'`); n != 0 {
		t.Fatalf("%d contention ledger rows are not completed", n)
	}
	if d := db.deadlocks(t) - deadlocksBefore; d != 0 {
		t.Fatalf("deadlocks during contention = %d, want 0", d)
	}
	if fixtureWrites.Load() < 2 {
		t.Fatalf("fixture writes = %d, want at least 2 committed lock windows: the overlap proves nothing", fixtureWrites.Load())
	}
	t.Logf("contention: same key %v; distinct keys %v with %d fixture writes; 0 deadlocks", same, distinct, fixtureWrites.Load())
}
