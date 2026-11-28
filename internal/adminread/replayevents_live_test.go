// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// TestAdminReadReplayEventsLiveProof is the end-to-end pool/reader
// proof for the replay-events lane: it builds a scratch database
// carrying the core fact_replay_events table with the real core
// column types, opens the reader store against it, and proves the
// bounded list (ordering, selectors, default limit) plus the
// reader-role grant (SELECT-only role reads; writes refuse). It
// runs only when the fixture environment sets ESHU_TEST_PG_DSN;
// otherwise it skips, per the sessionstore fixture convention.
func TestAdminReadReplayEventsLiveProof(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: reader-pool proof needs a live database")
	}
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()

	scratch := fmt.Sprintf("adminread_replayevents_proof_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)")
	}()

	scratchDSN := withDatabase(t, base, scratch)
	schema := `
CREATE TABLE fact_replay_events (
    replay_event_id TEXT PRIMARY KEY,
    work_item_id TEXT NOT NULL,
    scope_id TEXT NOT NULL,
    generation_id TEXT NOT NULL,
    failure_class TEXT NULL,
    operator_note TEXT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    replay_attempt_baseline BIGINT NULL,
    prior_admission_wait_attempts BIGINT NULL
)`
	scratchPool, err := pgxpool.New(ctx, scratchDSN)
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	defer scratchPool.Close()
	if _, err := scratchPool.Exec(ctx, schema); err != nil {
		t.Fatalf("create audit table: %v", err)
	}

	seed := `
INSERT INTO fact_replay_events
    (replay_event_id, work_item_id, scope_id, generation_id,
     failure_class, operator_note, created_at,
     replay_attempt_baseline, prior_admission_wait_attempts)
VALUES
    ('event-1', 'work-1', 'scope-1', 'gen-1',
     'build_failed', 'operator redo', '2026-03-04T05:06:07Z', 4, 2),
    ('event-2', 'work-1', 'scope-1', 'gen-1',
     NULL, NULL, '2026-03-04T06:06:07Z', NULL, NULL),
    ('event-3', 'work-2', 'scope-2', 'gen-1',
     'build_failed', NULL, '2026-03-04T04:06:07Z', NULL, NULL)`
	if _, err := scratchPool.Exec(ctx, seed); err != nil {
		t.Fatalf("seed audit table: %v", err)
	}

	store, err := NewStore(ctx, Config{DSN: scratchDSN, MaxConns: 2})
	if err != nil {
		t.Fatalf("open reader store: %v", err)
	}
	defer store.Close()

	items, err := store.ListReplayEvents(ctx, apilibadmin.ReplayEventFilter{})
	if err != nil {
		t.Fatalf("bounded list: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("bounded list rows = %d, want 3", len(items))
	}
	if items[0].ReplayEventID != "event-2" || items[1].ReplayEventID != "event-1" || items[2].ReplayEventID != "event-3" {
		t.Fatalf("bounded list order = %v, want created_at DESC (event-2 event-1 event-3)", replayEventIDs(items))
	}
	if items[1].FailureClass == nil || *items[1].FailureClass != "build_failed" {
		t.Errorf("event-1 failure_class = %v, want build_failed", items[1].FailureClass)
	}
	if items[1].ReplayAttemptBaseline == nil || *items[1].ReplayAttemptBaseline != 4 {
		t.Errorf("event-1 baseline = %v, want 4", items[1].ReplayAttemptBaseline)
	}
	if items[0].FailureClass != nil || items[0].OperatorNote != nil {
		t.Errorf("event-2 keeps nil pointers: %+v", items[0])
	}

	filtered, err := store.ListReplayEvents(ctx, apilibadmin.ReplayEventFilter{WorkItemID: "work-1"})
	if err != nil {
		t.Fatalf("work-item filter: %v", err)
	}
	if len(filtered) != 2 {
		t.Errorf("work-item rows = %v, want 2 for work-1", replayEventIDs(filtered))
	}
	paged, err := store.ListReplayEvents(ctx, apilibadmin.ReplayEventFilter{Limit: 1})
	if err != nil {
		t.Fatalf("limit 1: %v", err)
	}
	if len(paged) != 1 || paged[0].ReplayEventID != "event-2" {
		t.Errorf("limit 1 rows = %v, want [event-2]", replayEventIDs(paged))
	}

	// A canceled context fails the read: the store honors the
	// caller's bound instead of running unbounded.
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := store.ListReplayEvents(canceled, apilibadmin.ReplayEventFilter{}); err == nil {
		t.Error("canceled context: want the failure, got nil")
	}

	// Reader-role grant proof: a role holding only USAGE + SELECT on
	// the audit table reads through the same query text, and any
	// write refuses.
	role := fmt.Sprintf("adminread_replayevents_proof_reader_%d", os.Getpid())
	if _, err := scratchPool.Exec(ctx, "CREATE ROLE "+role+" WITH NOLOGIN"); err != nil {
		t.Fatalf("create proof role: %v", err)
	}
	defer func() {
		for _, cleanup := range []string{
			"REVOKE ALL ON fact_replay_events FROM " + role,
			"REVOKE ALL ON SCHEMA public FROM " + role,
			"REVOKE " + role + " FROM CURRENT_USER",
			"DROP ROLE " + role,
		} {
			if _, err := scratchPool.Exec(ctx, cleanup); err != nil {
				t.Logf("role cleanup %q: %v", cleanup, err)
			}
		}
	}()
	for _, grant := range []string{
		"GRANT USAGE ON SCHEMA public TO " + role,
		"GRANT SELECT ON fact_replay_events TO " + role,
		"GRANT " + role + " TO CURRENT_USER",
	} {
		if _, err := scratchPool.Exec(ctx, grant); err != nil {
			t.Fatalf("grant %q: %v", grant, err)
		}
	}
	rolePool, err := pgxpool.New(ctx, scratchDSN)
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
	query, args := buildListReplayEventsQuery(apilibadmin.ReplayEventFilter{})
	pgRows, err := conn.Query(ctx, query, args...)
	if err != nil {
		t.Fatalf("reader-role list: %v", err)
	}
	roleItems, err := scanReplayEvents(pgRows)
	pgRows.Close()
	if err != nil {
		t.Fatalf("reader-role scan: %v", err)
	}
	if len(roleItems) != 3 {
		t.Errorf("reader-role rows = %d, want 3", len(roleItems))
	}
	if _, err := conn.Exec(ctx, "SET ROLE NONE"); err != nil {
		t.Fatalf("drop proof role: %v", err)
	}
	if _, err := conn.Exec(ctx, "SET ROLE "+role); err != nil {
		t.Fatalf("re-assume proof role: %v", err)
	}
	if _, err := conn.Exec(ctx, "INSERT INTO fact_replay_events (replay_event_id) VALUES ('w-nope')"); err == nil {
		t.Error("reader-role write: want the refusal, got nil")
	}
	if _, err := conn.Exec(ctx, "SET ROLE NONE"); err != nil {
		t.Fatalf("release proof role: %v", err)
	}
}

func replayEventIDs(items []apilibadmin.ReplayEvent) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ReplayEventID)
	}
	return ids
}
