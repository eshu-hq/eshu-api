// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// TestActiveWorkSupersededGenerationExcludesProjectorAndReducer pins #13681:
// superseded-generation work items in ('pending', 'retrying', 'failed',
// 'dead_letter') must be excluded for BOTH stage='reducer' and
// stage='projector' across the shared generation predicate and the grouped-mode
// candidate-scope prefilter, while active-generation rows and live
// claimed/running rows remain visible.
func TestActiveWorkSupersededGenerationExcludesProjectorAndReducer(t *testing.T) {
	t.Parallel()

	const wantStages = "stage IN ('reducer', 'projector')"
	if !strings.Contains(activeFactWorkItemsScopeJoinWhere, "work."+wantStages) {
		t.Fatalf("activeFactWorkItemsScopeJoinWhere must exclude superseded generations for both reducer and projector:\n%s", activeFactWorkItemsScopeJoinWhere)
	}
	if !strings.Contains(activeWorkSummaryScopeStateCTEs, "WHERE "+wantStages) {
		t.Fatalf("activeWorkSummaryScopeStateCTEs must include projector scopes in stale-generation candidate prefilter (grouped branch):\n%s", activeWorkSummaryScopeStateCTEs)
	}
	// Active-generation dead letters must remain counted (excluded only when
	// generation_id differs from the active generation or active_generation_id
	// is NULL and the generation itself is superseded).
	for _, want := range []string{
		"work.generation_id <> scope_state.active_generation_id",
		"scope_state.active_generation_id IS NULL",
		"stale_generation.status = 'superseded'",
		"work.status IN ('pending', 'retrying', 'failed', 'dead_letter')",
	} {
		if !strings.Contains(activeFactWorkItemsScopeJoinWhere, want) {
			t.Fatalf("activeFactWorkItemsScopeJoinWhere missing active-generation guard %q:\n%s", want, activeFactWorkItemsScopeJoinWhere)
		}
	}
	// Claimed/running rows must never be suppressed by the stale-generation filter.
	if strings.Contains(activeFactWorkItemsScopeJoinWhere, "'claimed'") || strings.Contains(activeFactWorkItemsScopeJoinWhere, "'running'") {
		t.Fatalf("activeFactWorkItemsScopeJoinWhere must not suppress live claimed/running rows:\n%s", activeFactWorkItemsScopeJoinWhere)
	}
	if !strings.Contains(activeWorkSummaryQuery, "work."+wantStages) {
		t.Fatalf("activeWorkSummaryQuery missing updated stage predicate")
	}
}

type recordedQuery struct {
	sql  string
	args []any
}

type fakeCoordinatorRows struct {
	rows [][]any
	idx  int
}

func (r *fakeCoordinatorRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeCoordinatorRows) Scan(dest ...any) error {
	vals := r.rows[r.idx-1]
	if len(dest) != len(vals) {
		return fmt.Errorf("scan dest=%d vals=%d", len(dest), len(vals))
	}
	for i, val := range vals {
		switch d := dest[i].(type) {
		case *string:
			*d = val.(string)
		case *int64:
			*d = val.(int64)
		case *int:
			*d = val.(int)
		case *float64:
			*d = val.(float64)
		case *bool:
			*d = val.(bool)
		default:
			return fmt.Errorf("unsupported dest %T at %d", dest[i], i)
		}
	}
	return nil
}

func (r *fakeCoordinatorRows) Err() error   { return nil }
func (r *fakeCoordinatorRows) Close() error { return nil }

type recordingCoordinatorQueryer struct {
	queries []recordedQuery
	respond func(sql string) [][]any
}

func (q *recordingCoordinatorQueryer) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	q.queries = append(q.queries, recordedQuery{sql: query, args: slices.Clone(args)})
	if q.respond != nil {
		return &fakeCoordinatorRows{rows: q.respond(query)}, nil
	}
	return &fakeCoordinatorRows{}, nil
}

// TestCoordinatorPendingQueriesExcludeDeactivatedAndAbandonedItems pins #13681:
// pending workflow_work_items owned by disabled/deactivated collector_instances
// (NOT enabled OR deactivated_at IS NOT NULL) or unclaimed past the bounded TTL
// must be excluded from work-item status counts, oldest_pending_age_seconds,
// and collector backpressure, while keeping non-pending statuses and live
// pending rows intact.
func TestCoordinatorPendingQueriesExcludeDeactivatedAndAbandonedItems(t *testing.T) {
	t.Parallel()

	asOf := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	wantCutoff := asOf.Add(-defaultCoordinatorPendingTTL)

	queryer := &recordingCoordinatorQueryer{
		respond: func(query string) [][]any {
			switch {
			case strings.Contains(query, "WITH workflow_collector_backpressure AS"):
				return nil
			case strings.Contains(query, "AS oldest_pending_age_seconds") && strings.Contains(query, "FROM workflow_claims"):
				return [][]any{{0, 0, float64(0)}}
			case strings.Contains(query, "AS recent_failed_runs"):
				return [][]any{{int64(0), int64(0), int64(0)}}
			case strings.Contains(query, "FROM workflow_work_items") && strings.Contains(query, "GROUP BY") && !strings.Contains(query, "last_failure_class"):
				return [][]any{{"completed", int64(12)}}
			default:
				return nil
			}
		},
	}

	snap, err := readCoordinatorSnapshot(context.Background(), queryer, asOf, SourceBackpressureConfig{})
	if err != nil {
		t.Fatalf("readCoordinatorSnapshot() error = %v", err)
	}
	if snap == nil {
		t.Fatal("readCoordinatorSnapshot() = nil, want non-nil snapshot for completed work items")
	}
	if snap.OldestPendingAge != 0 {
		t.Fatalf("OldestPendingAge = %s, want 0", snap.OldestPendingAge)
	}

	var sawCounts, sawClaimSnap, sawBackpressure bool
	for _, rec := range queryer.queries {
		switch {
		case strings.Contains(rec.sql, "FROM workflow_work_items") && strings.Contains(rec.sql, "GROUP BY") && !strings.Contains(rec.sql, "workflow_collector_backpressure") && !strings.Contains(rec.sql, "last_failure_class"):
			sawCounts = true
			assertPendingFilterSQL(t, "work_item_status_counts", rec.sql)
			if len(rec.args) != 1 || !rec.args[0].(time.Time).Equal(wantCutoff) {
				t.Fatalf("work_item_status_counts args = %v, want [%v]", rec.args, wantCutoff)
			}
		case strings.Contains(rec.sql, "WITH workflow_collector_backpressure AS"):
			sawBackpressure = true
			assertPendingFilterSQL(t, "collector_backpressure", rec.sql)
			if len(rec.args) != 2 || !rec.args[0].(time.Time).Equal(asOf) || !rec.args[1].(time.Time).Equal(wantCutoff) {
				t.Fatalf("collector_backpressure args = %v, want [%v %v]", rec.args, asOf, wantCutoff)
			}
		case strings.Contains(rec.sql, "AS oldest_pending_age_seconds") && strings.Contains(rec.sql, "FROM workflow_claims"):
			sawClaimSnap = true
			assertPendingFilterSQL(t, "claim_snapshot", rec.sql)
			if len(rec.args) != 2 || !rec.args[0].(time.Time).Equal(asOf) || !rec.args[1].(time.Time).Equal(wantCutoff) {
				t.Fatalf("claim_snapshot args = %v, want [%v %v]", rec.args, asOf, wantCutoff)
			}
		}
	}
	if !sawCounts || !sawClaimSnap || !sawBackpressure {
		t.Fatalf("expected all three coordinator pending queries to run: counts=%v claimSnap=%v backpressure=%v",
			sawCounts, sawClaimSnap, sawBackpressure)
	}

	// Changing the TTL must rotate CoordinatorSummarySourceSHA256.
	if !slices.Contains(coordinatorSummaryStatements(), defaultCoordinatorPendingTTL.String()) {
		t.Fatalf("coordinatorSummaryStatements() must include defaultCoordinatorPendingTTL (%s)", defaultCoordinatorPendingTTL)
	}
}

func assertPendingFilterSQL(t *testing.T, label, sqlText string) {
	t.Helper()
	for _, want := range []string{
		"FROM collector_instances AS inst",
		"inst.instance_id = work.collector_instance_id",
		"inst.collector_kind = work.collector_kind",
		"NOT inst.enabled OR inst.deactivated_at IS NOT NULL",
		"COALESCE(work.visible_at, work.created_at) >=",
	} {
		if !strings.Contains(sqlText, want) {
			t.Fatalf("%s SQL missing active-pending predicate %q:\n%s", label, want, sqlText)
		}
	}
}
