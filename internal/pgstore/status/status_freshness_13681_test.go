// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	statuspkg "github.com/eshu-hq/eshu-sdk/runtimecontract/status"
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
// pending workflow_work_items owned by disabled, claims-disabled, or
// deactivated collector_instances or unclaimed past the 7-day window must be
// excluded from work-item status counts, oldest_pending_age_seconds, and
// collector backpressure, while keeping non-pending statuses and live pending
// rows intact.
func TestCoordinatorPendingQueriesExcludeDeactivatedAndAbandonedItems(t *testing.T) {
	t.Parallel()

	asOf := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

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

	var sawCounts, sawClaimSnap, sawBackpressure, sawFailureClasses bool
	for _, rec := range queryer.queries {
		switch {
		case strings.Contains(rec.sql, "FROM workflow_work_items") && strings.Contains(rec.sql, "GROUP BY") && !strings.Contains(rec.sql, "workflow_collector_backpressure") && !strings.Contains(rec.sql, "last_failure_class"):
			sawCounts = true
			assertPendingFilterSQL(t, "work_item_status_counts", rec.sql)
			if len(rec.args) != 1 || !rec.args[0].(time.Time).Equal(asOf) {
				t.Fatalf("work_item_status_counts args = %v, want [%v]", rec.args, asOf)
			}
		case strings.Contains(rec.sql, "WITH workflow_collector_backpressure AS"):
			sawBackpressure = true
			assertPendingFilterSQL(t, "collector_backpressure", rec.sql)
			if len(rec.args) != 1 || !rec.args[0].(time.Time).Equal(asOf) {
				t.Fatalf("collector_backpressure args = %v, want [%v]", rec.args, asOf)
			}
		case strings.Contains(rec.sql, "last_failure_class"):
			sawFailureClasses = true
			assertPendingFilterSQL(t, "collector_backpressure_failure_classes", rec.sql)
			if len(rec.args) != 1 || !rec.args[0].(time.Time).Equal(asOf) {
				t.Fatalf("collector_backpressure_failure_classes args = %v, want [%v]", rec.args, asOf)
			}
		case strings.Contains(rec.sql, "AS oldest_pending_age_seconds") && strings.Contains(rec.sql, "FROM workflow_claims"):
			sawClaimSnap = true
			assertPendingFilterSQL(t, "claim_snapshot", rec.sql)
			if len(rec.args) != 1 || !rec.args[0].(time.Time).Equal(asOf) {
				t.Fatalf("claim_snapshot args = %v, want [%v]", rec.args, asOf)
			}
		}
	}
	if !sawCounts || !sawClaimSnap || !sawBackpressure || !sawFailureClasses {
		t.Fatalf("expected all four coordinator pending queries to run: counts=%v claimSnap=%v backpressure=%v failureClasses=%v",
			sawCounts, sawClaimSnap, sawBackpressure, sawFailureClasses)
	}
}

// TestReadCoordinatorSnapshotFiltersDeactivatedAndAbandonedPending drives
// readCoordinatorSnapshot through an in-memory SQL-predicate-evaluating fake
// queryer and feeds the resulting CoordinatorSnapshot into status.BuildReport
// (#13681). Reverting any of the pending SQL guards in workflow_status.go
// (7-day TTL, NOT inst.enabled, NOT inst.claims_enabled, or
// inst.deactivated_at IS NOT NULL) allows the corresponding excluded pending
// row into WorkItemStatusCounts and OldestPendingAge and flips health from
// healthy to stalled, causing this test to fail.
func TestReadCoordinatorSnapshotFiltersDeactivatedAndAbandonedPending(t *testing.T) {
	t.Parallel()

	asOf := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	type fakeInstance struct {
		enabled       bool
		claimsEnabled bool
		deactivated   bool
	}
	type fakeWorkItem struct {
		status     string
		instanceID string
		visibleAt  time.Time
	}

	instances := map[string]fakeInstance{
		"inst-active":      {enabled: true, claimsEnabled: true, deactivated: false},
		"inst-disabled":    {enabled: false, claimsEnabled: true, deactivated: false},
		"inst-claims-off":  {enabled: true, claimsEnabled: false, deactivated: false},
		"inst-deactivated": {enabled: true, claimsEnabled: true, deactivated: true},
	}

	baseItems := []fakeWorkItem{
		{status: "completed", instanceID: "inst-active", visibleAt: asOf.Add(-time.Hour)},
		{status: "pending", instanceID: "inst-disabled", visibleAt: asOf.Add(-20 * time.Minute)},
		{status: "pending", instanceID: "inst-claims-off", visibleAt: asOf.Add(-20 * time.Minute)},
		{status: "pending", instanceID: "inst-deactivated", visibleAt: asOf.Add(-20 * time.Minute)},
		{status: "pending", instanceID: "inst-orphaned-old", visibleAt: asOf.Add(-10 * 24 * time.Hour)},
	}

	evalPendingVisible := func(sqlText string, args []any, item fakeWorkItem) bool {
		if item.status != "pending" {
			return true
		}
		inst, exists := instances[item.instanceID]
		hasLiveActiveBranch := strings.Contains(sqlText, "AND inst.enabled") &&
			strings.Contains(sqlText, "AND inst.claims_enabled") &&
			strings.Contains(sqlText, "AND inst.deactivated_at IS NULL")
		hasOrphanGraceBranch := strings.Contains(sqlText, "COALESCE(visible_at, created_at) >= $1::timestamptz - INTERVAL '7 days'") &&
			strings.Contains(sqlText, "AND NOT EXISTS")
		if hasLiveActiveBranch && exists {
			return inst.enabled && inst.claimsEnabled && !inst.deactivated
		}
		if hasOrphanGraceBranch && !exists && len(args) >= 1 {
			if clock, ok := args[0].(time.Time); ok {
				return !item.visibleAt.Before(clock.Add(-7 * 24 * time.Hour))
			}
		}
		return true
	}

	runSnapshot := func(items []fakeWorkItem) (*statuspkg.CoordinatorSnapshot, statuspkg.Report) {
		queryer := &predicateEvaluatingCoordinatorQueryer{
			eval: func(sqlText string, args []any) [][]any {
				switch {
				case strings.Contains(sqlText, "WITH workflow_collector_backpressure AS"):
					return nil
				case strings.Contains(sqlText, "FROM workflow_work_items") && strings.Contains(sqlText, "GROUP BY") &&
					!strings.Contains(sqlText, "last_failure_class"):
					counts := map[string]int64{}
					for _, item := range items {
						if evalPendingVisible(sqlText, args, item) {
							counts[item.status]++
						}
					}
					names := make([]string, 0, len(counts))
					for name := range counts {
						names = append(names, name)
					}
					sort.Strings(names)
					out := make([][]any, 0, len(names))
					for _, name := range names {
						out = append(out, []any{name, counts[name]})
					}
					return out
				case strings.Contains(sqlText, "AS oldest_pending_age_seconds") && strings.Contains(sqlText, "FROM workflow_claims"):
					var oldest time.Time
					for _, item := range items {
						if item.status != "pending" || !evalPendingVisible(sqlText, args, item) {
							continue
						}
						if oldest.IsZero() || item.visibleAt.Before(oldest) {
							oldest = item.visibleAt
						}
					}
					var ageSec float64
					if !oldest.IsZero() && len(args) >= 1 {
						if clock, ok := args[0].(time.Time); ok && clock.After(oldest) {
							ageSec = clock.Sub(oldest).Seconds()
						}
					}
					return [][]any{{0, 0, ageSec}}
				case strings.Contains(sqlText, "AS recent_failed_runs"):
					return [][]any{{int64(0), int64(0), int64(0)}}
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
			t.Fatal("readCoordinatorSnapshot() = nil, want non-nil snapshot")
		}
		report := statuspkg.BuildReport(statuspkg.RawSnapshot{
			AsOf:        asOf,
			Coordinator: snap,
		}, statuspkg.DefaultOptions())
		return snap, report
	}

	// 1. All pending rows are disabled, claims-disabled, deactivated, or >7d old:
	// every pending row must be filtered out and health must stay healthy.
	filteredSnap, filteredReport := runSnapshot(baseItems)
	if len(filteredSnap.WorkItemStatusCounts) != 1 ||
		filteredSnap.WorkItemStatusCounts[0].Name != "completed" ||
		filteredSnap.WorkItemStatusCounts[0].Count != 1 {
		t.Fatalf("filtered WorkItemStatusCounts = %+v, want [{completed 1}]", filteredSnap.WorkItemStatusCounts)
	}
	if filteredSnap.OldestPendingAge != 0 {
		t.Fatalf("filtered OldestPendingAge = %s, want 0", filteredSnap.OldestPendingAge)
	}
	if filteredReport.Health.State != "healthy" {
		t.Fatalf("filtered Health = %+v, want healthy", filteredReport.Health)
	}

	// 2. Positive contrast: a live active-instance pending row past StallAfter
	// MUST remain counted, set OldestPendingAge, and classify health as stalled.
	withLivePending := append(slices.Clone(baseItems), fakeWorkItem{
		status:     "pending",
		instanceID: "inst-active",
		visibleAt:  asOf.Add(-20 * time.Minute),
	})
	stalledSnap, stalledReport := runSnapshot(withLivePending)
	if len(stalledSnap.WorkItemStatusCounts) != 2 ||
		stalledSnap.WorkItemStatusCounts[1].Name != "pending" ||
		stalledSnap.WorkItemStatusCounts[1].Count != 1 {
		t.Fatalf("live pending WorkItemStatusCounts = %+v, want completed=1 and pending=1", stalledSnap.WorkItemStatusCounts)
	}
	if stalledSnap.OldestPendingAge != 20*time.Minute {
		t.Fatalf("live pending OldestPendingAge = %s, want 20m", stalledSnap.OldestPendingAge)
	}
	if stalledReport.Health.State != "stalled" {
		t.Fatalf("live pending Health = %+v, want stalled", stalledReport.Health)
	}

	// 3. Live active-instance pending row OLDER than 7 days MUST STILL remain
	// counted and trigger stalled so a genuine stuck backlog never reads healthy.
	withLiveStuckOld := append(slices.Clone(baseItems), fakeWorkItem{
		status:     "pending",
		instanceID: "inst-active",
		visibleAt:  asOf.Add(-10 * 24 * time.Hour),
	})
	oldStalledSnap, oldStalledReport := runSnapshot(withLiveStuckOld)
	if len(oldStalledSnap.WorkItemStatusCounts) != 2 ||
		oldStalledSnap.WorkItemStatusCounts[1].Name != "pending" ||
		oldStalledSnap.WorkItemStatusCounts[1].Count != 1 {
		t.Fatalf("live >7d pending WorkItemStatusCounts = %+v, want completed=1 and pending=1", oldStalledSnap.WorkItemStatusCounts)
	}
	if oldStalledSnap.OldestPendingAge != 10*24*time.Hour {
		t.Fatalf("live >7d pending OldestPendingAge = %s, want 10d", oldStalledSnap.OldestPendingAge)
	}
	if oldStalledReport.Health.State != "stalled" {
		t.Fatalf("live >7d pending Health = %+v, want stalled", oldStalledReport.Health)
	}
}

type predicateEvaluatingCoordinatorQueryer struct {
	eval func(sqlText string, args []any) [][]any
}

func (q *predicateEvaluatingCoordinatorQueryer) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	return &fakeCoordinatorRows{rows: q.eval(query, args)}, nil
}

// TestSummarySourceSHA256DriftGuard is a local drift guard pinning the stored
// summary statement digests so accidental SQL edits here surface explicitly
// rather than silently falling back from status_summary_snapshots (#13681).
func TestSummarySourceSHA256DriftGuard(t *testing.T) {
	t.Parallel()

	const wantActiveWorkSHA256 = "785acf2f3f2ab843522ef8b0b9af9d44e4da330850416bf7135ca381143d47fe"
	const wantCoordinatorSHA256 = "9780f04b0211a4dc471b7774286b1f7083eb8480f4ea3d182766f53b0310f8ea"

	if got := ActiveWorkSummarySourceSHA256(); got != wantActiveWorkSHA256 {
		t.Errorf("ActiveWorkSummarySourceSHA256() = %q, want %q", got, wantActiveWorkSHA256)
	}
	if got := CoordinatorSummarySourceSHA256(); got != wantCoordinatorSHA256 {
		t.Errorf("CoordinatorSummarySourceSHA256() = %q, want %q", got, wantCoordinatorSHA256)
	}
}

func assertPendingFilterSQL(t *testing.T, label, sqlText string) {
	t.Helper()
	for _, want := range []string{
		"EXISTS (",
		"FROM collector_instances AS inst",
		"inst.instance_id = workflow_work_items.collector_instance_id",
		"inst.collector_kind = workflow_work_items.collector_kind",
		"AND inst.enabled",
		"AND inst.claims_enabled",
		"AND inst.deactivated_at IS NULL",
		"COALESCE(visible_at, created_at) >= $1::timestamptz - INTERVAL '7 days'",
		"AND NOT EXISTS (",
	} {
		if !strings.Contains(sqlText, want) {
			t.Fatalf("%s SQL missing active-pending predicate clause %q:\n%s", label, want, sqlText)
		}
	}
}

// TestAbandonedHistoricalFailedPredicatesPinGuards hermetically pins the guard
// clauses of both abandonedHistoricalFailedWorkItemsPredicateSQL and
// generationCountsQuery so deleting any safety guard fails before digest checks
// (#13681).
func TestAbandonedHistoricalFailedPredicatesPinGuards(t *testing.T) {
	t.Parallel()

	for _, want := range []string{
		"work.stage IN ('reducer', 'projector')",
		"work.status IN ('failed', 'dead_letter')",
		"scope_state.active_generation_id IS NULL",
		"stale_generation.status = 'failed'",
		"stale_generation.activated_at IS NULL",
		"stale_generation.ingested_at < $1::timestamptz - INTERVAL '7 days'",
		"scope_state.scope_kind = 'vulnerability_intelligence'",
		"scope_state.scope_kind = 'repository'",
		"sel.state <> 'selected'",
		"sel.state = 'selected'",
		"live.status IN ('pending', 'claimed', 'running', 'retrying')",
	} {
		if !strings.Contains(abandonedHistoricalFailedWorkItemsPredicateSQL, want) {
			t.Fatalf("abandonedHistoricalFailedWorkItemsPredicateSQL missing guard %q:\n%s", want, abandonedHistoricalFailedWorkItemsPredicateSQL)
		}
		if !strings.Contains(activeWorkSummaryQuery, want) {
			t.Fatalf("activeWorkSummaryQuery missing abandoned-failed guard %q", want)
		}
	}
	for _, want := range []string{
		"WITH failed_generations AS MATERIALIZED",
		"s.active_generation_id IS NULL",
		"sg.activated_at IS NULL",
		"sg.ingested_at < $1::timestamptz - INTERVAL '7 days'",
		"s.scope_kind = 'vulnerability_intelligence'",
		"s.scope_kind = 'repository'",
		"sel.state <> 'selected'",
		"sel.state = 'selected'",
		"live.status IN ('pending', 'claimed', 'running', 'retrying')",
		"HAVING COUNT(*) > 0",
	} {
		if !strings.Contains(generationCountsQuery, want) {
			t.Fatalf("generationCountsQuery missing guard %q:\n%s", want, generationCountsQuery)
		}
	}
}
