// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	statuspkg "github.com/eshu-hq/eshu-sdk/runtimecontract/status"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type sqlDBQueryer struct {
	db *sql.DB
}

func (q sqlDBQueryer) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return q.db.QueryContext(ctx, query, args...)
}

// TestCoordinatorPendingFilters13681Live proves the real PostgreSQL dialect
// semantics of workflowPendingItemActivePredicateSQL across
// work_item_status_counts, oldest_pending_age_seconds, collector_backpressure,
// and collector_backpressure_failure_classes (#13681):
//   - disabled, claims-disabled, and deactivated collector_instances rows are
//     excluded at any age
//   - orphaned pending rows (no collector_instances row) stay visible during
//     the 7-day startup grace window and age out after 7 days (including when
//     visible_at IS NULL and created_at drives the boundary)
//   - live enabled, claims-enabled instances remain counted at any age (>7d)
//     so a genuine stuck backlog still surfaces as stalled
func TestCoordinatorPendingFilters13681Live(t *testing.T) {
	t.Parallel()

	rawDSN := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if rawDSN == "" {
		t.Skip("set ESHU_TEST_PG_DSN to run the live coordinator pending filter proof")
	}

	ctx := context.Background()
	adminDB, err := sql.Open("pgx", rawDSN)
	if err != nil {
		t.Fatalf("open admin db: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := adminDB.Close(); closeErr != nil {
			t.Errorf("close admin db: %v", closeErr)
		}
	})

	schema := fmt.Sprintf("coord_pending_13681_%d", time.Now().UTC().UnixNano())
	if _, err := adminDB.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if _, dropErr := adminDB.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`); dropErr != nil {
			t.Errorf("drop schema %s: %v", schema, dropErr)
		}
	})

	u, err := url.Parse(rawDSN)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	testDB, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatalf("open schema db: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := testDB.Close(); closeErr != nil {
			t.Errorf("close schema db: %v", closeErr)
		}
	})

	ddl := `
CREATE TABLE collector_instances (
	instance_id TEXT NOT NULL,
	collector_kind TEXT NOT NULL,
	mode TEXT NOT NULL DEFAULT 'continuous',
	enabled BOOLEAN NOT NULL DEFAULT TRUE,
	bootstrap BOOLEAN NOT NULL DEFAULT FALSE,
	claims_enabled BOOLEAN NOT NULL DEFAULT TRUE,
	display_name TEXT,
	last_observed_at TIMESTAMPTZ,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	deactivated_at TIMESTAMPTZ,
	configuration JSONB NOT NULL DEFAULT '{}'::jsonb,
	PRIMARY KEY (instance_id, collector_kind)
);
CREATE TABLE workflow_runs (
	run_id TEXT PRIMARY KEY,
	status TEXT NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE workflow_run_completeness (
	completeness_id TEXT PRIMARY KEY,
	status TEXT NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE workflow_work_items (
	work_item_id TEXT PRIMARY KEY,
	collector_kind TEXT NOT NULL,
	collector_instance_id TEXT NOT NULL,
	source_system TEXT NOT NULL,
	scope_id TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	visible_at TIMESTAMPTZ,
	last_failure_class TEXT,
	last_failure_operation TEXT
);
CREATE TABLE collector_terminal_failure_acknowledgements (
	collector_kind TEXT NOT NULL,
	collector_instance_id TEXT NOT NULL,
	scope_id TEXT NOT NULL,
	failure_class TEXT NOT NULL DEFAULT '',
	failure_at TIMESTAMPTZ NOT NULL,
	acknowledged_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE workflow_claims (
	claim_id TEXT PRIMARY KEY,
	work_item_id TEXT NOT NULL,
	status TEXT NOT NULL,
	claimed_at TIMESTAMPTZ NOT NULL,
	lease_expires_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE collector_generation_dead_letters (
	id TEXT PRIMARY KEY,
	collector_kind TEXT NOT NULL,
	source_system TEXT NOT NULL,
	status TEXT NOT NULL,
	failure_class TEXT
);
CREATE TABLE workflow_claim_pacing (
	signal TEXT NOT NULL,
	domain TEXT NOT NULL,
	engaged BOOLEAN NOT NULL DEFAULT FALSE,
	engaged_at TIMESTAMPTZ
);
`
	if _, err := testDB.ExecContext(ctx, ddl); err != nil {
		t.Fatalf("create tables: %v", err)
	}

	asOf := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	seedInstances := `
INSERT INTO collector_instances (instance_id, collector_kind, enabled, claims_enabled, last_observed_at, deactivated_at, updated_at) VALUES
	('inst-active',      'git', TRUE,  TRUE,  $1::timestamptz, NULL,                               $1::timestamptz),
	('inst-disabled',    'git', FALSE, TRUE,  $1::timestamptz, NULL,                               $1::timestamptz),
	('inst-claims-off',  'git', TRUE,  FALSE, $1::timestamptz, NULL,                               $1::timestamptz),
	('inst-deactivated', 'git', TRUE,  TRUE,  $1::timestamptz, $1::timestamptz - INTERVAL '1 day', $1::timestamptz)
`
	if _, err := testDB.ExecContext(ctx, seedInstances, asOf); err != nil {
		t.Fatalf("seed instances: %v", err)
	}

	// Phase 1: only non-active pending items (disabled, claims-disabled,
	// deactivated, orphaned >7d with NULL visible_at, and future-retry on
	// disabled instance) plus a completed row. Health must be healthy and
	// pending/oldest_pending_age/backpressure failure classes must all be 0.
	seedExcluded := `
INSERT INTO workflow_work_items (work_item_id, collector_kind, collector_instance_id, source_system, status, created_at, updated_at, visible_at, last_failure_class) VALUES
	('w-done',        'git', 'inst-active',      'github', 'completed', $1::timestamptz - INTERVAL '1 hour',  $1::timestamptz - INTERVAL '1 hour',  NULL,                                 NULL),
	('w-disabled',    'git', 'inst-disabled',    'github', 'pending',   $1::timestamptz - INTERVAL '30 min',  $1::timestamptz - INTERVAL '30 min',  $1::timestamptz - INTERVAL '30 min',  NULL),
	('w-claims-off',  'git', 'inst-claims-off',  'github', 'pending',   $1::timestamptz - INTERVAL '18 days', $1::timestamptz - INTERVAL '18 days', $1::timestamptz - INTERVAL '18 days', NULL),
	('w-deactivated', 'git', 'inst-deactivated', 'github', 'pending',   $1::timestamptz - INTERVAL '50 days', $1::timestamptz - INTERVAL '50 days', $1::timestamptz - INTERVAL '50 days', NULL),
	('w-orphan-old',  'git', 'inst-deleted',     'github', 'pending',   $1::timestamptz - INTERVAL '8 days',  $1::timestamptz - INTERVAL '8 days',  NULL,                                 NULL),
	('w-disabled-fc', 'git', 'inst-disabled',    'github', 'pending',   $1::timestamptz - INTERVAL '10 min',  $1::timestamptz - INTERVAL '10 min',  $1::timestamptz + INTERVAL '10 min',  'rate_limited')
`
	if _, err := testDB.ExecContext(ctx, seedExcluded, asOf); err != nil {
		t.Fatalf("seed excluded work items: %v", err)
	}

	snap1, err := readCoordinatorSnapshot(ctx, sqlDBQueryer{db: testDB}, asOf, SourceBackpressureConfig{})
	if err != nil {
		t.Fatalf("phase 1 readCoordinatorSnapshot: %v", err)
	}
	if len(snap1.WorkItemStatusCounts) != 1 || snap1.WorkItemStatusCounts[0].Name != "completed" || snap1.WorkItemStatusCounts[0].Count != 1 {
		t.Fatalf("phase 1 WorkItemStatusCounts = %+v, want [{completed 1}]", snap1.WorkItemStatusCounts)
	}
	if snap1.OldestPendingAge != 0 {
		t.Fatalf("phase 1 OldestPendingAge = %s, want 0", snap1.OldestPendingAge)
	}
	if len(snap1.CollectorBackpressure) != 0 {
		t.Fatalf("phase 1 CollectorBackpressure = %+v, want empty", snap1.CollectorBackpressure)
	}
	if rep1 := statuspkg.BuildReport(statuspkg.RawSnapshot{AsOf: asOf, Coordinator: snap1}, statuspkg.DefaultOptions()); rep1.Health.State != "healthy" {
		t.Fatalf("phase 1 Health = %+v, want healthy", rep1.Health)
	}

	// Phase 2: an orphaned pending row inside the 7-day grace window stays
	// visible so startup items before ReconcileInstances are never hidden.
	if _, err := testDB.ExecContext(ctx, `
INSERT INTO workflow_work_items (work_item_id, collector_kind, collector_instance_id, source_system, status, created_at, updated_at, visible_at)
VALUES ('w-orphan-grace', 'git', 'inst-booting', 'github', 'pending', $1::timestamptz - INTERVAL '25 min', $1::timestamptz - INTERVAL '25 min', NULL)
`, asOf); err != nil {
		t.Fatalf("seed orphan grace item: %v", err)
	}
	snap2, err := readCoordinatorSnapshot(ctx, sqlDBQueryer{db: testDB}, asOf, SourceBackpressureConfig{})
	if err != nil {
		t.Fatalf("phase 2 readCoordinatorSnapshot: %v", err)
	}
	if snap2.OldestPendingAge != 25*time.Minute {
		t.Fatalf("phase 2 OldestPendingAge = %s, want 25m", snap2.OldestPendingAge)
	}

	// Phase 3: a >7-day pending row on a LIVE enabled, claims-enabled instance
	// MUST remain counted, report its full age (9 days), and trigger stalled so
	// a genuinely stuck backlog never reads healthy.
	if _, err := testDB.ExecContext(ctx, `
INSERT INTO workflow_work_items (work_item_id, collector_kind, collector_instance_id, source_system, status, created_at, updated_at, visible_at, last_failure_class)
VALUES ('w-live-stuck-9d', 'git', 'inst-active', 'github', 'pending', $1::timestamptz - INTERVAL '9 days', $1::timestamptz - INTERVAL '9 days', $1::timestamptz - INTERVAL '9 days', NULL),
       ('w-live-retry',    'git', 'inst-active', 'github', 'pending', $1::timestamptz - INTERVAL '5 min',  $1::timestamptz - INTERVAL '5 min',  $1::timestamptz + INTERVAL '5 min',  'timeout')
`, asOf); err != nil {
		t.Fatalf("seed live stuck items: %v", err)
	}
	snap3, err := readCoordinatorSnapshot(ctx, sqlDBQueryer{db: testDB}, asOf, SourceBackpressureConfig{})
	if err != nil {
		t.Fatalf("phase 3 readCoordinatorSnapshot: %v", err)
	}
	if snap3.OldestPendingAge != 9*24*time.Hour {
		t.Fatalf("phase 3 OldestPendingAge = %s, want 9d", snap3.OldestPendingAge)
	}
	rep3 := statuspkg.BuildReport(statuspkg.RawSnapshot{AsOf: asOf, Coordinator: snap3}, statuspkg.DefaultOptions())
	if rep3.Health.State != "stalled" {
		t.Fatalf("phase 3 Health = %+v, want stalled for >7d pending item on live active instance", rep3.Health)
	}
	var sawActiveTimeout bool
	for _, bp := range snap3.CollectorBackpressure {
		if bp.CollectorInstanceID == "inst-active" {
			for _, fc := range bp.FailureClassCounts {
				if fc.Name == "timeout" && fc.Count == 1 {
					sawActiveTimeout = true
				}
			}
		}
	}
	if !sawActiveTimeout {
		t.Fatalf("phase 3 CollectorBackpressure = %+v, want inst-active failure class timeout=1", snap3.CollectorBackpressure)
	}
}

// TestGenerationAndWorkItemFilters13681Live proves the real PostgreSQL dialect
// semantics of generationCountsQuery and activeWorkSummaryQuery together
// (#13681):
//   - superseded failed generations (scope has a newer active_generation_id)
//     are excluded from both generationCounts["failed"] and queue.dead_letter
//   - never-activated failed generations older than 7 days with no live work
//     are excluded for one-shot vulnerability_intelligence scopes and for
//     non-selected repository scopes
//   - recent (<=7d) failures, >7d failures that still have live work, >7d
//     failures that were previously activated (activated_at IS NOT NULL), >7d
//     failures on scopes that have an older active generation (not superseded),
//     >7d failures on non-VI/non-repository scopes, >7d failures on selected or
//     unobserved repositories, and failed work items whose generation status is
//     not 'failed' all remain counted so live degradation is never hidden
func TestGenerationAndWorkItemFilters13681Live(t *testing.T) {
	t.Parallel()

	rawDSN := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if rawDSN == "" {
		t.Skip("set ESHU_TEST_PG_DSN to run the live generation/work-item filter proof")
	}

	ctx := context.Background()
	adminDB, err := sql.Open("pgx", rawDSN)
	if err != nil {
		t.Fatalf("open admin db: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := adminDB.Close(); closeErr != nil {
			t.Errorf("close admin db: %v", closeErr)
		}
	})

	schema := fmt.Sprintf("gen_failed_13681_%d", time.Now().UTC().UnixNano())
	if _, err := adminDB.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if _, dropErr := adminDB.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`); dropErr != nil {
			t.Errorf("drop schema %s: %v", schema, dropErr)
		}
	})

	u, err := url.Parse(rawDSN)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	testDB, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatalf("open schema db: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := testDB.Close(); closeErr != nil {
			t.Errorf("close schema db: %v", closeErr)
		}
	})

	ddl := `
CREATE TABLE ingestion_scopes (
	scope_id TEXT PRIMARY KEY,
	scope_kind TEXT NOT NULL,
	status TEXT NOT NULL,
	active_generation_id TEXT
);
CREATE TABLE scope_generations (
	generation_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	status TEXT NOT NULL,
	ingested_at TIMESTAMPTZ NOT NULL,
	activated_at TIMESTAMPTZ
);
CREATE TABLE repository_selection_observations (
	scope_id TEXT NOT NULL,
	selector_id TEXT NOT NULL,
	state TEXT NOT NULL,
	PRIMARY KEY (scope_id, selector_id)
);
CREATE TABLE fact_work_items (
	work_item_id TEXT PRIMARY KEY,
	scope_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	stage TEXT NOT NULL,
	domain TEXT NOT NULL,
	status TEXT NOT NULL,
	conflict_domain TEXT,
	conflict_key TEXT,
	visible_at TIMESTAMPTZ,
	claim_until TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL,
	reopened_at TIMESTAMPTZ,
	updated_at TIMESTAMPTZ NOT NULL,
	payload JSONB NOT NULL DEFAULT '{}'::jsonb,
	failure_class TEXT,
	failure_message TEXT,
	failure_details TEXT,
	provenance_edge_identity_upgrade_required BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE TABLE shared_projection_intents (
	intent_id TEXT PRIMARY KEY,
	projection_domain TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	reopened_at TIMESTAMPTZ,
	completed_at TIMESTAMPTZ
);
CREATE TABLE shared_projection_partition_leases (
	projection_domain TEXT NOT NULL,
	partition_key TEXT NOT NULL,
	lease_owner TEXT,
	lease_expires_at TIMESTAMPTZ
);
CREATE TABLE graph_projection_phase_state (
	scope_id TEXT NOT NULL,
	acceptance_unit_id TEXT NOT NULL,
	source_run_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	keyspace TEXT NOT NULL,
	phase TEXT NOT NULL
);
CREATE TABLE cross_scope_completion_upgrade_markers (
	marker_name TEXT PRIMARY KEY
);
`
	if _, err := testDB.ExecContext(ctx, ddl); err != nil {
		t.Fatalf("create schema tables: %v", err)
	}

	exec := func(label, stmt string, args ...any) {
		t.Helper()
		if _, err := testDB.ExecContext(ctx, stmt, args...); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
	}

	asOf := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	exec("seed historical scopes", `
INSERT INTO ingestion_scopes (scope_id, scope_kind, status, active_generation_id)
VALUES
  ('pkg-superseded', 'package_registry', 'active', 'gen-pkg-active'),
  ('vi-old-abandoned', 'vulnerability_intelligence', 'failed', NULL),
  ('repo-unlisted-old', 'repository', 'failed', NULL)`)
	exec("seed historical generations", `
INSERT INTO scope_generations (generation_id, scope_id, status, ingested_at, activated_at)
VALUES
  ('gen-pkg-old-failed', 'pkg-superseded', 'failed', $1, $1),
  ('gen-pkg-active', 'pkg-superseded', 'active', $2, $2),
  ('gen-vi-old', 'vi-old-abandoned', 'failed', $1, NULL),
  ('gen-repo-unlisted', 'repo-unlisted-old', 'failed', $1, NULL)`,
		asOf.Add(-40*24*time.Hour), asOf.Add(-2*24*time.Hour))
	exec("seed historical selection", `
INSERT INTO repository_selection_observations (scope_id, selector_id, state)
VALUES ('repo-unlisted-old', 'sel-1', 'not_listed')`)
	exec("seed historical work items", `
INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, created_at, updated_at, failure_class)
VALUES
  ('wi-pkg-old', 'pkg-superseded', 'gen-pkg-old-failed', 'projector', 'source_local', 'dead_letter', $1, $1, 'admission_timeout'),
  ('wi-vi-old', 'vi-old-abandoned', 'gen-vi-old', 'projector', 'source_local', 'dead_letter', $1, $1, 'admission_timeout'),
  ('wi-vi-old-reducer-failed', 'vi-old-abandoned', 'gen-vi-old', 'reducer', 'source_local', 'failed', $1, $1, 'admission_timeout'),
  ('wi-repo-unlisted', 'repo-unlisted-old', 'gen-repo-unlisted', 'projector', 'source_local', 'dead_letter', $1, $1, 'admission_timeout')`,
		asOf.Add(-40*24*time.Hour))

	queryer := sqlDBQueryer{db: testDB}
	genCounts1, err := listNamedCounts(ctx, queryer, generationCountsQuery, "list generation counts", asOf.UTC())
	if err != nil {
		t.Fatalf("phase 1 listNamedCounts(generationCountsQuery): %v", err)
	}
	if got := generationHistoryFromCounts(genCounts1).Failed; got != 0 {
		t.Fatalf("phase 1 GenerationHistory.Failed = %d, want 0 (counts=%+v)", got, genCounts1)
	}
	aw1, err := readActiveWorkSummary(ctx, queryer, asOf.UTC())
	if err != nil {
		t.Fatalf("phase 1 readActiveWorkSummary: %v", err)
	}
	if aw1.Queue.DeadLetter != 0 {
		t.Fatalf("phase 1 Queue.DeadLetter = %d, want 0", aw1.Queue.DeadLetter)
	}
	if aw1.Queue.Failed != 0 {
		t.Fatalf("phase 1 Queue.Failed = %d, want 0", aw1.Queue.Failed)
	}

	// Phase 2: positive controls MUST remain visible and count as failed/dead_letter.
	exec("seed live scopes", `
INSERT INTO ingestion_scopes (scope_id, scope_kind, status, active_generation_id)
VALUES
  ('vi-recent', 'vulnerability_intelligence', 'failed', NULL),
  ('vi-old-live', 'vulnerability_intelligence', 'failed', NULL),
  ('repo-selected-old', 'repository', 'failed', NULL),
  ('repo-unobserved-old', 'repository', 'failed', NULL),
  ('vi-old-activated', 'vulnerability_intelligence', 'failed', NULL),
  ('vi-old-active-scope', 'vulnerability_intelligence', 'active', 'gen-vi-older-active'),
  ('vi-old-nonfailed-gen', 'vulnerability_intelligence', 'pending', NULL),
  ('pkg-old-failed', 'package_registry', 'failed', NULL)`)
	exec("seed live generations", `
INSERT INTO scope_generations (generation_id, scope_id, status, ingested_at, activated_at)
VALUES
  ('gen-vi-recent', 'vi-recent', 'failed', $1, NULL),
  ('gen-vi-old-live', 'vi-old-live', 'failed', $2, NULL),
  ('gen-repo-selected', 'repo-selected-old', 'failed', $2, NULL),
  ('gen-repo-unobserved', 'repo-unobserved-old', 'failed', $2, NULL),
  ('gen-vi-old-activated', 'vi-old-activated', 'failed', $2, $2),
  ('gen-vi-older-active', 'vi-old-active-scope', 'active', $3, $3),
  ('gen-vi-newer-failed', 'vi-old-active-scope', 'failed', $2, NULL),
  ('gen-vi-old-pending', 'vi-old-nonfailed-gen', 'pending', $2, NULL),
  ('gen-pkg-old-only', 'pkg-old-failed', 'failed', $2, NULL)`,
		asOf.Add(-2*24*time.Hour), asOf.Add(-40*24*time.Hour), asOf.Add(-45*24*time.Hour))
	exec("seed live selection", `
INSERT INTO repository_selection_observations (scope_id, selector_id, state)
VALUES ('repo-selected-old', 'sel-1', 'selected')`)
	exec("seed live work items", `
INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, created_at, updated_at, failure_class)
VALUES
  ('wi-vi-recent', 'vi-recent', 'gen-vi-recent', 'projector', 'source_local', 'dead_letter', $1, $1, 'admission_timeout'),
  ('wi-vi-old-live-dl', 'vi-old-live', 'gen-vi-old-live', 'projector', 'source_local', 'dead_letter', $2, $2, 'admission_timeout'),
  ('wi-vi-old-live-retry', 'vi-old-live', 'gen-vi-old-live', 'reducer', 'source_local', 'retrying', $3, $3, 'transient'),
  ('wi-repo-selected', 'repo-selected-old', 'gen-repo-selected', 'projector', 'source_local', 'dead_letter', $2, $2, 'admission_timeout'),
  ('wi-repo-unobserved', 'repo-unobserved-old', 'gen-repo-unobserved', 'projector', 'source_local', 'dead_letter', $2, $2, 'admission_timeout'),
  ('wi-vi-old-activated', 'vi-old-activated', 'gen-vi-old-activated', 'projector', 'source_local', 'dead_letter', $2, $2, 'admission_timeout'),
  ('wi-vi-newer-failed', 'vi-old-active-scope', 'gen-vi-newer-failed', 'reducer', 'source_local', 'failed', $2, $2, 'admission_timeout'),
  ('wi-vi-old-nonfailed-gen', 'vi-old-nonfailed-gen', 'gen-vi-old-pending', 'reducer', 'source_local', 'failed', $2, $2, 'admission_timeout'),
  ('wi-pkg-old-only', 'pkg-old-failed', 'gen-pkg-old-only', 'projector', 'source_local', 'dead_letter', $2, $2, 'admission_timeout')`,
		asOf.Add(-2*24*time.Hour), asOf.Add(-40*24*time.Hour), asOf.Add(-1*time.Minute))

	genCounts2, err := listNamedCounts(ctx, queryer, generationCountsQuery, "list generation counts", asOf.UTC())
	if err != nil {
		t.Fatalf("phase 2 listNamedCounts(generationCountsQuery): %v", err)
	}
	if got := generationHistoryFromCounts(genCounts2).Failed; got != 7 {
		t.Fatalf("phase 2 GenerationHistory.Failed = %d, want 7 (counts=%+v)", got, genCounts2)
	}
	aw2, err := readActiveWorkSummary(ctx, queryer, asOf.UTC())
	if err != nil {
		t.Fatalf("phase 2 readActiveWorkSummary: %v", err)
	}
	if aw2.Queue.DeadLetter != 6 {
		t.Fatalf("phase 2 Queue.DeadLetter = %d, want 6", aw2.Queue.DeadLetter)
	}
	if aw2.Queue.Failed != 2 {
		t.Fatalf("phase 2 Queue.Failed = %d, want 2", aw2.Queue.Failed)
	}
}
