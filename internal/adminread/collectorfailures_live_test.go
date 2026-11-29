// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// failuresLiveSchema is the core column shape of the three tables the
// lane reads (eshu migrations 014, 015, and 231 plus the later
// last_failure_operation and last_failure_status_code columns), with
// the failed_terminal index the list seeks. The pinned migration 367
// then adds the projection columns verbatim.
const failuresLiveSchema = `
CREATE TABLE collector_instances (
    instance_id TEXT PRIMARY KEY,
    collector_kind TEXT NOT NULL,
    mode TEXT NOT NULL DEFAULT 'continuous',
    enabled BOOLEAN NOT NULL,
    configuration JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_observed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deactivated_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE workflow_work_items (
    work_item_id TEXT PRIMARY KEY,
    collector_kind TEXT NOT NULL,
    collector_instance_id TEXT NOT NULL,
    scope_id TEXT NOT NULL,
    status TEXT NOT NULL,
    last_failure_class TEXT NULL,
    last_failure_message TEXT NULL,
    last_failure_operation TEXT NULL,
    last_failure_status_code INTEGER NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX workflow_work_items_failed_terminal_instance_updated_idx
    ON workflow_work_items (collector_kind, collector_instance_id, updated_at DESC, work_item_id)
    WHERE status = 'failed_terminal';
CREATE TABLE collector_terminal_failure_acknowledgements (
    collector_kind TEXT NOT NULL,
    collector_instance_id TEXT NOT NULL,
    scope_id TEXT NOT NULL,
    failure_class TEXT NOT NULL DEFAULT '',
    failure_at TIMESTAMPTZ NOT NULL,
    work_item_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    actor_class TEXT NOT NULL,
    actor_id_hash TEXT NOT NULL DEFAULT '',
    correlation_id TEXT NULL,
    acknowledged_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (collector_kind, collector_instance_id, scope_id)
)`

// failuresLiveSeed stages instance li (jira, 1 h interval, projected)
// with five scopes, plus stale (enabled, never projected), off
// (disabled), and gone (deactivated). Expected for li, oldest-first by
// scope: s1 one unacknowledged item; s2 an unacknowledged newer failure
// of another class plus the acknowledged older one; s3 resolved by a
// later completed row (absent); s4 outside the 3 h window (absent); s5
// a free-text class (unknown) and a non-token operation (unknown).
const failuresLiveSeed = `
INSERT INTO collector_instances (instance_id, collector_kind, enabled, configuration, deactivated_at) VALUES
    ('li', 'jira', true, '{"scan_interval":"1h","token":"secret-value"}', NULL),
    ('stale', 'jira', true, '{"token":"secret-value"}', NULL),
    ('off', 'jira', false, '{}', NULL),
    ('gone', 'jira', true, '{}', now() - interval '1 day');
UPDATE collector_instances
   SET extension_hosted = false, scan_interval_ns = 3600000000000, projection_version = 1,
       projection_source_sha256 = collector_instance_configuration_sha256(configuration)
 WHERE instance_id IN ('li', 'gone');
INSERT INTO workflow_work_items (work_item_id, collector_kind, collector_instance_id, scope_id, status, last_failure_class, last_failure_message, last_failure_operation, last_failure_status_code, updated_at) VALUES
    ('w1', 'jira', 'li', 's1', 'failed_terminal', 'permission_hidden', 'provider said 403 for secret-value', 'fetch_page', 403, now() - interval '10 minutes'),
    ('w2a', 'jira', 'li', 's2', 'failed_terminal', 'permission_hidden', NULL, 'fetch_page', NULL, now() - interval '50 minutes'),
    ('w2b', 'jira', 'li', 's2', 'failed_terminal', 'deleted', NULL, 'fetch_page', NULL, now() - interval '20 minutes'),
    ('w3', 'jira', 'li', 's3', 'failed_terminal', 'archived', NULL, 'fetch_page', NULL, now() - interval '40 minutes'),
    ('w3c', 'jira', 'li', 's3', 'completed', NULL, NULL, NULL, NULL, now() - interval '30 minutes'),
    ('w4', 'jira', 'li', 's4', 'failed_terminal', 'archived', NULL, 'fetch_page', NULL, now() - interval '4 hours'),
    ('w5', 'jira', 'li', 's5', 'failed_terminal', 'HTTP 500 from https://x', NULL, 'GET /issues', NULL, now() - interval '5 minutes'),
    ('wx', 'jira', 'stale', 's1', 'failed_terminal', 'deleted', NULL, 'fetch_page', NULL, now() - interval '5 minutes');
INSERT INTO collector_terminal_failure_acknowledgements (collector_kind, collector_instance_id, scope_id, failure_class, failure_at, work_item_id, reason, actor_class, acknowledged_at)
    SELECT 'jira', 'li', 's2', 'permission_hidden', updated_at, 'w2a', 'known outage', 'shared_token', now() - interval '45 minutes'
      FROM workflow_work_items WHERE work_item_id = 'w2a'`

// TestAdminReadCollectorFailuresLiveProof runs the three statements
// against a scratch database (pinned migration 367 applied verbatim)
// under a role holding exactly the three core column grants: the
// expected pages with limit 1, the empty page for a kind mismatch and a
// disabled, deactivated, or unknown instance, the fail-closed error for
// an enabled not-current instance, 42501 for every ungranted read shape
// (configuration, SELECT *, whole-row, row_to_json, configuration in a
// WHERE clause, failure message and status code, acknowledgement
// reason), and every write refused. It runs only when ESHU_TEST_PG_DSN
// is set.
func TestAdminReadCollectorFailuresLiveProof(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: collector-failures reader proof needs a live database")
	}
	migration, err := os.ReadFile(filepath.Clean("../../contracts/upstream/367_collector_instances_projection.sql"))
	if err != nil {
		t.Fatalf("read pinned migration 367: %v", err)
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()
	scratch := fmt.Sprintf("adminread_failures_proof_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)") }()

	scratchPool, err := pgxpool.New(ctx, withDatabase(t, base, scratch))
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	defer scratchPool.Close()
	for _, stmt := range []string{failuresLiveSchema, string(migration), failuresLiveSeed} {
		if _, err := scratchPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("stage scratch tables: %v", err)
		}
	}
	role := fmt.Sprintf("adminread_failures_reader_%d", os.Getpid())
	if _, err := scratchPool.Exec(ctx, "CREATE ROLE "+role+" WITH NOLOGIN"); err != nil {
		t.Fatalf("create proof role: %v", err)
	}
	defer func() {
		for _, cleanup := range []string{
			"REVOKE ALL ON collector_instances FROM " + role,
			"REVOKE ALL ON workflow_work_items FROM " + role,
			"REVOKE ALL ON collector_terminal_failure_acknowledgements FROM " + role,
			"REVOKE ALL ON SCHEMA public FROM " + role,
			"REVOKE " + role + " FROM CURRENT_USER",
			"DROP ROLE " + role,
		} {
			if _, err := scratchPool.Exec(ctx, cleanup); err != nil {
				t.Logf("role cleanup %q: %v", cleanup, err)
			}
		}
	}()
	grants := []string{"GRANT USAGE ON SCHEMA public TO " + role, "GRANT " + role + " TO CURRENT_USER"}
	for _, grant := range CollectorFailuresGrants {
		grants = append(grants, strings.Replace(grant, "TO eshu_api_admin_read", "TO "+role, 1))
	}
	for _, grant := range grants {
		if _, err := scratchPool.Exec(ctx, grant); err != nil {
			t.Fatalf("grant %q: %v", grant, err)
		}
	}
	// The role session lives on its own pool, closed before the role
	// cleanup runs, so no connection returns to scratchPool under SET ROLE.
	rolePool, err := pgxpool.New(ctx, withDatabase(t, base, scratch))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	defer rolePool.Close()
	conn, err := rolePool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire role conn: %v", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SET ROLE "+role); err != nil {
		t.Fatalf("assume proof role: %v", err)
	}
	store := NewStoreFromPool(connPool{conn: conn})

	type item struct {
		scope, class, op, workItem string
		ack                        bool
	}
	read := func(kind, instance, cursor string, limit int) ([]item, apilibadmin.TerminalFailureListPage) {
		t.Helper()
		page, err := store.ListTerminalFailures(ctx, apilibadmin.TerminalFailureListFilter{
			CollectorKind: kind, InstanceID: instance, Limit: limit, Cursor: cursor,
		})
		if err != nil {
			t.Fatalf("list %s/%s cursor %q: %v", kind, instance, cursor, err)
		}
		var out []item
		for _, it := range page.Items {
			if it.Acknowledged == it.AcknowledgedAt.IsZero() {
				t.Errorf("%s: acknowledged %v with acknowledged_at %v", it.ScopeID, it.Acknowledged, it.AcknowledgedAt)
			}
			out = append(out, item{it.ScopeID, it.FailureClass, it.FailureOperation, it.WorkItemID, it.Acknowledged})
		}
		return out, page
	}
	wantPages := [][]item{
		{{"s1", "permission_hidden", "fetch_page", "w1", false}},
		{{"s2", "deleted", "fetch_page", "w2b", false}, {"s2", "permission_hidden", "fetch_page", "w2a", true}},
		{{"s5", "unknown", "unknown", "w5", false}},
	}
	cursor := ""
	for i, want := range wantPages {
		got, page := read("jira", "li", cursor, 1)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("page %d = %v, want %v", i, got, want)
		}
		last := i == len(wantPages)-1
		if page.Truncated == last || (page.NextCursor == "") != last {
			t.Errorf("page %d: truncated %v next %q, want truncated %v", i, page.Truncated, page.NextCursor, !last)
		}
		cursor = page.NextCursor
	}
	if all, _ := read("jira", "li", "", 0); len(all) != 4 {
		t.Errorf("default limit: %d items, want 4", len(all))
	}
	for _, tc := range [][2]string{{"aws", "li"}, {"jira", "off"}, {"jira", "gone"}, {"jira", "nope"}} {
		if got, page := read(tc[0], tc[1], "", 0); len(got) != 0 || page.Truncated {
			t.Errorf("%s/%s: %v, want the empty page", tc[0], tc[1], got)
		}
	}
	if _, err := store.ListTerminalFailures(ctx, apilibadmin.TerminalFailureListFilter{CollectorKind: "jira", InstanceID: "stale"}); !errors.Is(err, ErrCollectorInstanceProjectionNotCurrent) {
		t.Errorf("stale instance: err = %v, want ErrCollectorInstanceProjectionNotCurrent", err)
	}

	for _, denied := range []string{
		"SELECT configuration FROM collector_instances",
		"SELECT * FROM collector_instances",
		"SELECT c FROM collector_instances AS c",
		"SELECT row_to_json(c) FROM collector_instances AS c",
		"SELECT instance_id FROM collector_instances WHERE configuration IS NOT NULL",
		"SELECT projection_source_sha256 FROM collector_instances",
		"SELECT projection_version FROM collector_instances",
		"SELECT last_failure_message FROM workflow_work_items",
		"SELECT last_failure_status_code FROM workflow_work_items",
		"SELECT * FROM workflow_work_items",
		"SELECT reason FROM collector_terminal_failure_acknowledgements",
		"SELECT work_item_id FROM collector_terminal_failure_acknowledgements",
		"UPDATE workflow_work_items SET status = 'completed'",
		"DELETE FROM collector_terminal_failure_acknowledgements",
		"INSERT INTO collector_instances (instance_id, collector_kind, enabled) VALUES ('x', 'jira', true)",
	} {
		_, err := conn.Exec(ctx, denied)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%q: err = %v, want insufficient_privilege (42501)", denied, err)
		}
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := store.ListTerminalFailures(canceled, apilibadmin.TerminalFailureListFilter{CollectorKind: "jira", InstanceID: "li"}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled read: err = %v, want context.Canceled preserved", err)
	}
}
