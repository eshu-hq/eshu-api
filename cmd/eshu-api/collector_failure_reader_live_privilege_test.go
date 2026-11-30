// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// readerPlanCacheModes are the plan_cache_mode values every least-privilege
// leg runs under, the same three the differential matrix covers.
var readerPlanCacheModes = []string{"force_generic_plan", "force_custom_plan", "auto"}

// sqlStateAsMode runs query as r on a connection whose session sets
// plan_cache_mode to mode and returns its SQLSTATE ("" on success).
func (db *retireLiveDB) sqlStateAsMode(t *testing.T, r liveRole, mode, query string) string {
	t.Helper()
	c, err := pgx.Connect(db.ctx, db.roleDSN(r, mode))
	if err != nil {
		t.Fatalf("connect as %s (%s): %v", r.name, mode, err)
	}
	defer func() { _ = c.Close(db.ctx) }()
	_, err = c.Exec(db.ctx, query)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	if err != nil {
		t.Fatalf("exec as %s (%s): %v", r.name, mode, err)
	}
	return ""
}

// requireReaderLeastPrivilege proves R reads exactly its manifest: the
// granted column lists answer, every other read shape, every write, and
// TRUNCATE is 42501, in each plan_cache_mode.
func requireReaderLeastPrivilege(t *testing.T, db *retireLiveDB, r liveRole) {
	t.Helper()
	granted := []string{
		`SELECT instance_id, collector_kind, enabled, deactivated_at, extension_hosted, scan_interval_ns, projection_current FROM collector_instances`,
		`SELECT work_item_id, collector_kind, collector_instance_id, scope_id, status, updated_at, last_failure_class, last_failure_operation FROM workflow_work_items`,
		`SELECT acknowledged_at, actor_class, collector_instance_id, collector_kind, correlation_id, failure_at, failure_class, reason, scope_id, work_item_id FROM collector_terminal_failure_acknowledgements`,
	}
	denied := []string{
		`SELECT configuration FROM collector_instances`,
		`SELECT projection_source_sha256 FROM collector_instances`,
		`SELECT projection_version FROM collector_instances`,
		`SELECT instance_id FROM collector_instances WHERE configuration IS NOT NULL`,
		`SELECT last_failure_message FROM workflow_work_items`,
		`SELECT last_failure_status_code FROM workflow_work_items`,
		`SELECT actor_id_hash FROM collector_terminal_failure_acknowledgements`,
		`SELECT count(*) FROM admin_replay_requests`,
	}
	for table, column := range map[string]string{
		"collector_instances": "collector_kind", "workflow_work_items": "collector_kind",
		"collector_terminal_failure_acknowledgements": "collector_kind", "admin_replay_requests": "status",
	} {
		denied = append(denied,
			`SELECT * FROM `+table,
			`INSERT INTO `+table+` DEFAULT VALUES`,
			`UPDATE `+table+` SET `+column+` = `+column,
			`DELETE FROM `+table,
			`TRUNCATE `+table)
	}
	for _, mode := range readerPlanCacheModes {
		for _, q := range granted {
			if got := db.sqlStateAsMode(t, r, mode, q); got != "" {
				t.Fatalf("[%s] granted read %.60q = %s, want success", mode, q, got)
			}
		}
		for _, q := range denied {
			if got := db.sqlStateAsMode(t, r, mode, q); got != sqlStateDenied {
				t.Errorf("[%s] %s as the reader = %q, want %s", mode, q, got, sqlStateDenied)
			}
		}
	}
}
