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

// acksLiveSeed stages, over failuresLiveSchema and the pinned migration
// 367: cur (jira, enabled, projected hosted), curoff (disabled,
// projected plain), gone (deactivated, projected hosted), and stale
// (disabled, never projected, the fence-suppressed shape). The
// acknowledgements cover every instance rule of the ruling; s2 on stale
// is the one hosted-sensitive record on a not-current instance.
const acksLiveSeed = `
INSERT INTO collector_instances (instance_id, collector_kind, enabled, configuration, deactivated_at) VALUES
    ('cur', 'jira', true, '{"token":"secret-value"}', NULL),
    ('curoff', 'jira', false, '{}', NULL),
    ('gone', 'jira', true, '{}', now() - interval '1 day'),
    ('stale', 'jira', false, '{"token":"secret-value"}', NULL);
UPDATE collector_instances
   SET extension_hosted = (instance_id <> 'curoff'), scan_interval_ns = 0, projection_version = 1,
       projection_source_sha256 = collector_instance_configuration_sha256(configuration)
 WHERE instance_id IN ('cur', 'curoff', 'gone');
INSERT INTO collector_terminal_failure_acknowledgements
    (collector_kind, collector_instance_id, scope_id, failure_class, failure_at, work_item_id, reason, actor_class, actor_id_hash, correlation_id, acknowledged_at) VALUES
    ('jira', 'cur', 's1', 'vendor.custom-fault', now() - interval '2 hours', 'w1', 'known outage', 'shared_token', 'hash-secret', 'corr-1', now() - interval '1 minute'),
    ('jira', 'curoff', 's1', 'vendor.custom-fault', now() - interval '2 hours', 'w2', 'r2', 'shared_token', 'hash-secret', NULL, now() - interval '2 minutes'),
    ('jira', 'gone', 's1', 'vendor.custom-fault', now() - interval '2 hours', 'w3', 'r3', 'shared_token', 'hash-secret', 'corr-3', now() - interval '3 minutes'),
    ('jira', 'stale', 's1', 'permission_hidden', now() - interval '2 hours', 'w4', 'r4', 'shared_token', 'hash-secret', 'corr-4', now() - interval '4 minutes'),
    ('jira', 'missing', 's1', 'vendor.custom-fault', now() - interval '2 hours', 'w5', 'r5', 'shared_token', 'hash-secret', 'corr-5', now() - interval '5 minutes'),
    ('aws', 'cur', 's1', 'vendor.custom-fault', now() - interval '2 hours', 'w6', 'r6', 'shared_token', 'hash-secret', 'corr-6', now() - interval '6 minutes'),
    ('jira', 'stale', 's2', 'vendor.custom-fault', now() - interval '2 hours', 'w7', 'r7', 'shared_token', 'hash-secret', 'corr-7', now() - interval '7 minutes')`

// acksLiveRole creates role on scratch with grants (each rewritten to
// the role), assumes it on a dedicated connection, and returns that
// connection; cleanup is registered on t.
func acksLiveRole(t *testing.T, ctx context.Context, scratch *pgxpool.Pool, dsn, role string, grants []string) *pgxpool.Conn {
	t.Helper()
	if _, err := scratch.Exec(ctx, "CREATE ROLE "+role+" WITH NOLOGIN"); err != nil {
		t.Fatalf("create proof role: %v", err)
	}
	t.Cleanup(func() {
		for _, cleanup := range []string{
			"REVOKE ALL ON collector_instances FROM " + role,
			"REVOKE ALL ON workflow_work_items FROM " + role,
			"REVOKE ALL ON collector_terminal_failure_acknowledgements FROM " + role,
			"REVOKE ALL ON SCHEMA public FROM " + role,
			"REVOKE " + role + " FROM CURRENT_USER",
			"DROP ROLE " + role,
		} {
			if _, err := scratch.Exec(context.Background(), cleanup); err != nil {
				t.Logf("role cleanup %q: %v", cleanup, err)
			}
		}
	})
	stmts := []string{"GRANT USAGE ON SCHEMA public TO " + role, "GRANT " + role + " TO CURRENT_USER"}
	for _, grant := range grants {
		stmts = append(stmts, strings.Replace(grant, "TO eshu_api_admin_read", "TO "+role, 1))
	}
	for _, stmt := range stmts {
		if _, err := scratch.Exec(ctx, stmt); err != nil {
			t.Fatalf("grant %q: %v", stmt, err)
		}
	}
	// The role session lives on its own pool, closed before the role
	// cleanup runs (t.Cleanup is LIFO), so no connection returns to
	// scratch under SET ROLE.
	rolePool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	t.Cleanup(rolePool.Close)
	conn, err := rolePool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire role conn: %v", err)
	}
	t.Cleanup(conn.Release)
	if _, err := conn.Exec(ctx, "SET ROLE "+role); err != nil {
		t.Fatalf("assume proof role: %v", err)
	}
	return conn
}

// requireDenied asserts every statement fails with 42501 on conn.
func requireDenied(t *testing.T, ctx context.Context, conn *pgxpool.Conn, leg string, statements []string) {
	t.Helper()
	for _, denied := range statements {
		_, err := conn.Exec(ctx, denied)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s %q: err = %v, want insufficient_privilege (42501)", leg, denied, err)
		}
	}
}

// TestAdminReadCollectorAcksLiveProof runs the acknowledgements reader
// against a scratch database (pinned migration 367 applied verbatim)
// under a role holding exactly CollectorAcksGrants: the expected records
// and classes for every instance rule, the fail-closed error for a
// sensitive record on a never-projected disabled instance and success
// once a filter excludes it, 42501 for every ungranted read shape, and
// writes refused. A second role holding the #322 and #321 manifests
// together serves both readers and still refuses actor_id_hash and
// configuration. It runs only when ESHU_TEST_PG_DSN is set.
func TestAdminReadCollectorAcksLiveProof(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: collector-acks reader proof needs a live database")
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
	t.Cleanup(admin.Close)
	scratch := fmt.Sprintf("adminread_acks_proof_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)") })
	dsn := withDatabase(t, base, scratch)
	scratchPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	t.Cleanup(scratchPool.Close)
	for _, stmt := range []string{failuresLiveSchema, string(migration), acksLiveSeed} {
		if _, err := scratchPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("stage scratch tables: %v", err)
		}
	}

	conn := acksLiveRole(t, ctx, scratchPool, dsn, fmt.Sprintf("adminread_acks_reader_%d", os.Getpid()), CollectorAcksGrants)
	store := NewStoreFromPool(connPool{conn: conn})
	read := func(filter apilibadmin.TerminalFailureAckListFilter) []string {
		t.Helper()
		records, err := store.ListTerminalFailureAcks(ctx, filter)
		if err != nil {
			t.Fatalf("list %+v: %v", filter, err)
		}
		var out []string
		for _, r := range records {
			if r.FailureAt.Location() != time.UTC || r.AcknowledgedAt.Location() != time.UTC || !r.FailureAt.Before(r.AcknowledgedAt) {
				t.Errorf("%s/%s: timestamps %v %v", r.InstanceID, r.ScopeID, r.FailureAt, r.AcknowledgedAt)
			}
			out = append(out, strings.Join([]string{
				r.CollectorKind, r.InstanceID, r.ScopeID, r.FailureClass,
				r.WorkItemID, r.Reason, r.ActorClass, r.CorrelationID,
			}, "|"))
		}
		return out
	}
	want := []string{
		"jira|cur|s1|extension_defined|w1|known outage|shared_token|corr-1",
		"jira|curoff|s1|unknown|w2|r2|shared_token|",
		"jira|gone|s1|extension_defined|w3|r3|shared_token|corr-3",
		"jira|stale|s1|permission_hidden|w4|r4|shared_token|corr-4",
		"jira|missing|s1|unknown|w5|r5|shared_token|corr-5",
		"aws|cur|s1|unknown|w6|r6|shared_token|corr-6",
	}
	if got := read(apilibadmin.TerminalFailureAckListFilter{ScopeID: " s1 "}); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("scope s1 =\n%q\nwant\n%q", got, want)
	}
	if got := read(apilibadmin.TerminalFailureAckListFilter{ScopeID: "s1", Limit: 1}); fmt.Sprint(got) != fmt.Sprint(want[:1]) {
		t.Errorf("limit 1 = %q", got)
	}
	if got := read(apilibadmin.TerminalFailureAckListFilter{CollectorKind: "aws"}); fmt.Sprint(got) != fmt.Sprint(want[5:]) {
		t.Errorf("kind aws = %q", got)
	}
	if got := read(apilibadmin.TerminalFailureAckListFilter{CollectorKind: "jira", InstanceID: "stale", ScopeID: "s1"}); fmt.Sprint(got) != fmt.Sprint(want[3:4]) {
		t.Errorf("stale s1 = %q", got)
	}
	if got := read(apilibadmin.TerminalFailureAckListFilter{InstanceID: "nope"}); len(got) != 0 {
		t.Errorf("unknown instance = %q, want none", got)
	}
	for _, filter := range []apilibadmin.TerminalFailureAckListFilter{{}, {InstanceID: "stale"}, {ScopeID: "s2"}} {
		_, err := store.ListTerminalFailureAcks(ctx, filter)
		var nc *AckInstanceProjectionNotCurrentError
		if !errors.Is(err, ErrAckInstanceProjectionNotCurrent) || !errors.As(err, &nc) || nc.InstanceID != "stale" || nc.Kind != "jira" {
			t.Errorf("%+v: err = %v, want the not-current refusal for jira/stale", filter, err)
		}
	}

	requireDenied(t, ctx, conn, "acks manifest", []string{
		"SELECT actor_id_hash FROM collector_terminal_failure_acknowledgements",
		"SELECT * FROM collector_terminal_failure_acknowledgements",
		"SELECT a FROM collector_terminal_failure_acknowledgements AS a",
		"SELECT row_to_json(a) FROM collector_terminal_failure_acknowledgements AS a",
		"SELECT configuration FROM collector_instances",
		"SELECT * FROM collector_instances",
		"SELECT row_to_json(c) FROM collector_instances AS c",
		"SELECT enabled FROM collector_instances",
		"SELECT deactivated_at FROM collector_instances",
		"SELECT scan_interval_ns FROM collector_instances",
		"SELECT projection_source_sha256 FROM collector_instances",
		"SELECT projection_version FROM collector_instances",
		"SELECT work_item_id FROM workflow_work_items",
		"SELECT status FROM workflow_work_items",
		"UPDATE collector_terminal_failure_acknowledgements SET reason = 'x'",
		"DELETE FROM collector_terminal_failure_acknowledgements",
		"INSERT INTO collector_instances (instance_id, collector_kind, enabled) VALUES ('x', 'jira', true)",
	})

	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := store.ListTerminalFailureAcks(canceled, apilibadmin.TerminalFailureAckListFilter{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled read: err = %v, want context.Canceled preserved", err)
	}

	union := acksLiveRole(t, ctx, scratchPool, dsn, fmt.Sprintf("adminread_acks_union_%d", os.Getpid()),
		append(append([]string{}, CollectorFailuresGrants...), CollectorAcksGrants...))
	unionStore := NewStoreFromPool(connPool{conn: union})
	if got, err := unionStore.ListTerminalFailureAcks(ctx, apilibadmin.TerminalFailureAckListFilter{ScopeID: "s1"}); err != nil || len(got) != len(want) {
		t.Errorf("union acks: %d records, err %v", len(got), err)
	}
	if _, err := unionStore.ListTerminalFailures(ctx, apilibadmin.TerminalFailureListFilter{CollectorKind: "jira", InstanceID: "cur"}); err != nil {
		t.Errorf("union failures: %v", err)
	}
	requireDenied(t, ctx, union, "union", []string{
		"SELECT actor_id_hash FROM collector_terminal_failure_acknowledgements",
		"SELECT configuration FROM collector_instances",
		"SELECT * FROM collector_terminal_failure_acknowledgements",
		"SELECT last_failure_message FROM workflow_work_items",
	})
}
