// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

var _ replatformingRollupBatchReader = (*PostgresIaCManagementStore)(nil)

type recordedRollupSQLQuery struct {
	query string
	args  []any
}

type countThenEmptyRows struct {
	countReturned bool
	isCount       bool
}

func (r *countThenEmptyRows) Next() bool {
	if r.isCount && !r.countReturned {
		r.countReturned = true
		return true
	}
	return false
}

func (r *countThenEmptyRows) Scan(dest ...any) error {
	if ptr, ok := dest[0].(*int); ok {
		*ptr = 0
	}
	return nil
}

func (*countThenEmptyRows) Err() error   { return nil }
func (*countThenEmptyRows) Close() error { return nil }

type recordingRollupSQLQueryer struct {
	queries []recordedRollupSQLQuery
}

func (q *recordingRollupSQLQueryer) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	q.queries = append(q.queries, recordedRollupSQLQuery{
		query: query,
		args:  append([]any(nil), args...),
	})
	return &countThenEmptyRows{isCount: len(q.queries) == 1}, nil
}

// TestPostgresIaCManagementStoreRollupsUsesSingleSnapshotQuery proves the
// concrete Postgres adapter wires ListUnmanagedCloudResourcesUpTo so
// POST /api/v0/replatforming/rollups runs 1 COUNT + 1 LIMIT 10001 OFFSET 0
// snapshot query rather than looping OFFSET pages.
func TestPostgresIaCManagementStoreRollupsUsesSingleSnapshotQuery(t *testing.T) {
	t.Parallel()

	queryer := &recordingRollupSQLQueryer{}
	store := NewPostgresIaCManagementStoreWithReadStore(queryer)
	env := postRollupsEnvelope(t, store)
	if env.Data.Truncated || env.Data.RollupFindingsCount != 0 {
		t.Fatalf("unexpected envelope: %+v", env.Data)
	}
	if len(queryer.queries) != 2 {
		t.Fatalf("SQL statements = %d, want 2 (1 COUNT + 1 LIMIT 10001 snapshot)", len(queryer.queries))
	}
	listArgs := queryer.queries[1].args
	if len(listArgs) < 2 || listArgs[len(listArgs)-2] != replatformingRollupsMaxScan+1 || listArgs[len(listArgs)-1] != 0 {
		t.Fatalf("snapshot SQL tail args = %#v, want LIMIT=%d OFFSET=0", listArgs, replatformingRollupsMaxScan+1)
	}
}

func makeRollupFindingRows(count int) []ManagementFindingRow {
	rows := make([]ManagementFindingRow, count)
	for i := range rows {
		rows[i] = ManagementFindingRow{
			ID:               fmt.Sprintf("finding-%05d", i),
			Provider:         "aws",
			AccountID:        "123456789012",
			Region:           "us-east-1",
			ResourceType:     "aws_s3_bucket",
			ResourceID:       fmt.Sprintf("bucket-%05d", i),
			ARN:              fmt.Sprintf("arn:aws:s3:::bucket-%05d", i),
			FindingKind:      FindingKindUnmanagedCloudResource,
			ManagementStatus: ManagementStatusCloudOnly,
			ScopeID:          "aws:123456789012:us-east-1:s3",
		}
	}
	return rows
}

type staleCeilingCountPagedRollupStore struct {
	pagedReplatformingRollupStore
	reportedCount int
	listCalls     *atomic.Int64
}

func (s staleCeilingCountPagedRollupStore) CountUnmanagedCloudResources(context.Context, ManagementFilter) (int, error) {
	return s.reportedCount, nil
}

func (s staleCeilingCountPagedRollupStore) ListUnmanagedCloudResources(ctx context.Context, filter ManagementFilter) ([]ManagementFindingRow, error) {
	if s.listCalls != nil {
		s.listCalls.Add(1)
	}
	return s.pagedReplatformingRollupStore.ListUnmanagedCloudResources(ctx, filter)
}

type snapshotReplatformingRollupStore struct {
	rows          []ManagementFindingRow
	reportedCount int
	snapshotCalls *atomic.Int64
	lastLimit     *atomic.Int64
	pagedCalls    *atomic.Int64
}

func (s snapshotReplatformingRollupStore) CountUnmanagedCloudResources(context.Context, ManagementFilter) (int, error) {
	if s.reportedCount >= 0 {
		return s.reportedCount, nil
	}
	return len(s.rows), nil
}

func (s snapshotReplatformingRollupStore) ListUnmanagedCloudResources(context.Context, ManagementFilter) ([]ManagementFindingRow, error) {
	if s.pagedCalls != nil {
		s.pagedCalls.Add(1)
	}
	return nil, fmt.Errorf("unexpected paged fallback call when snapshot reader is available")
}

func (s snapshotReplatformingRollupStore) ListUnmanagedCloudResourcesUpTo(
	_ context.Context,
	_ ManagementFilter,
	limit int,
) ([]ManagementFindingRow, error) {
	if s.snapshotCalls != nil {
		s.snapshotCalls.Add(1)
	}
	if s.lastLimit != nil {
		s.lastLimit.Store(int64(limit))
	}
	if limit > 0 && len(s.rows) > limit {
		return append([]ManagementFindingRow(nil), s.rows[:limit]...), nil
	}
	return append([]ManagementFindingRow(nil), s.rows...), nil
}

type rollupPaginationEnvelope struct {
	Data struct {
		Limit               int  `json:"limit"`
		Offset              int  `json:"offset"`
		NextOffset          *int `json:"next_offset"`
		Truncated           bool `json:"truncated"`
		RollupFindingsCount int  `json:"rollup_findings_count"`
		TotalFindingsCount  int  `json:"total_findings_count"`
		Pagination          struct {
			Limit              int            `json:"limit"`
			TotalCount         int            `json:"total_count"`
			TotalCountAccuracy string         `json:"total_count_accuracy"`
			HasMore            bool           `json:"has_more"`
			NextArgs           map[string]any `json:"next_args"`
		} `json:"pagination"`
	} `json:"data"`
}

func postRollupsEnvelope(t *testing.T, store ManagementStore) rollupPaginationEnvelope {
	t.Helper()
	handler := &Handler{
		Profile:    querycontract.ProfileProduction,
		Management: store,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/replatforming/rollups",
		bytes.NewBufferString(`{"account_id":"123456789012","limit":10}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var env rollupPaginationEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return env
}

// TestReplatformingRollupsExactCeilingCountWithConcurrentInserts proves that
// when CountUnmanagedCloudResources returns exactly 10,000 while 10,025 rows
// exist (concurrent inserts), both the snapshot path and the paged fallback
// path detect ceilingExceeded=true, report truncated=true, and emit
// pagination.total_count_accuracy="lower_bound" rather than false exact.
func TestReplatformingRollupsExactCeilingCountWithConcurrentInserts(t *testing.T) {
	t.Parallel()

	rows := makeRollupFindingRows(replatformingRollupsMaxScan + 25)

	t.Run("paged fallback probes offset scanCap", func(t *testing.T) {
		t.Parallel()
		var listCalls atomic.Int64
		env := postRollupsEnvelope(t, staleCeilingCountPagedRollupStore{
			pagedReplatformingRollupStore: pagedReplatformingRollupStore{rows: rows},
			reportedCount:                 replatformingRollupsMaxScan,
			listCalls:                     &listCalls,
		})
		if !env.Data.Truncated {
			t.Fatal("expected truncated=true when concurrent rows exceed scan ceiling")
		}
		if env.Data.RollupFindingsCount != replatformingRollupsMaxScan {
			t.Fatalf("rollup_findings_count = %d, want %d", env.Data.RollupFindingsCount, replatformingRollupsMaxScan)
		}
		if env.Data.Pagination.TotalCountAccuracy != "lower_bound" {
			t.Fatalf("total_count_accuracy = %q, want lower_bound", env.Data.Pagination.TotalCountAccuracy)
		}
		if env.Data.NextOffset != nil || env.Data.Pagination.NextArgs != nil {
			t.Fatalf("expected nil next_offset/next_args, got %+v", env.Data)
		}
		// 20 pages of 500 + 1 single-row ceiling probe at offset 10000.
		if got := listCalls.Load(); got != 21 {
			t.Fatalf("paged list calls = %d, want 21", got)
		}
	})

	t.Run("single snapshot detects 10001 rows in one query", func(t *testing.T) {
		t.Parallel()
		var snapshotCalls, lastLimit, pagedCalls atomic.Int64
		env := postRollupsEnvelope(t, snapshotReplatformingRollupStore{
			rows:          rows,
			reportedCount: replatformingRollupsMaxScan,
			snapshotCalls: &snapshotCalls,
			lastLimit:     &lastLimit,
			pagedCalls:    &pagedCalls,
		})
		if got := snapshotCalls.Load(); got != 1 {
			t.Fatalf("snapshot calls = %d, want 1", got)
		}
		if got := pagedCalls.Load(); got != 0 {
			t.Fatalf("paged calls = %d, want 0", got)
		}
		if got := lastLimit.Load(); got != replatformingRollupsMaxScan+1 {
			t.Fatalf("snapshot limit = %d, want %d", got, replatformingRollupsMaxScan+1)
		}
		if !env.Data.Truncated {
			t.Fatal("expected truncated=true when snapshot returns 10,001 rows")
		}
		if env.Data.RollupFindingsCount != replatformingRollupsMaxScan {
			t.Fatalf("rollup_findings_count = %d, want %d", env.Data.RollupFindingsCount, replatformingRollupsMaxScan)
		}
		if env.Data.Pagination.TotalCountAccuracy != "lower_bound" {
			t.Fatalf("total_count_accuracy = %q, want lower_bound", env.Data.Pagination.TotalCountAccuracy)
		}
		if env.Data.TotalFindingsCount != replatformingRollupsMaxScan+1 {
			t.Fatalf("total_findings_count = %d, want %d (must match pagination.total_count)", env.Data.TotalFindingsCount, replatformingRollupsMaxScan+1)
		}
		if env.Data.Pagination.TotalCount != replatformingRollupsMaxScan+1 {
			t.Fatalf("pagination.total_count = %d, want %d", env.Data.Pagination.TotalCount, replatformingRollupsMaxScan+1)
		}
		if env.Data.NextOffset != nil || env.Data.Pagination.NextArgs != nil {
			t.Fatalf("expected nil next_offset/next_args, got %+v", env.Data)
		}
	})
}

// TestReplatformingRollupsSnapshotExactAtOrBelowCeiling proves that when the
// single-snapshot query returns <= 10,000 rows (including exactly 10,000 or
// fewer rows than an earlier COUNT(*) due to concurrent deletes), truncated
// stays false and total_findings_count matches the authoritative snapshot.
func TestReplatformingRollupsSnapshotExactAtOrBelowCeiling(t *testing.T) {
	t.Parallel()

	t.Run("concurrent_delete_uses_authoritative_snapshot", func(t *testing.T) {
		t.Parallel()
		var snapshotCalls, lastLimit, pagedCalls atomic.Int64
		env := postRollupsEnvelope(t, snapshotReplatformingRollupStore{
			rows:          makeRollupFindingRows(499),
			reportedCount: 500,
			snapshotCalls: &snapshotCalls,
			lastLimit:     &lastLimit,
			pagedCalls:    &pagedCalls,
		})
		if env.Data.Truncated || env.Data.Pagination.HasMore {
			t.Fatalf("expected truncated=false and has_more=false on complete snapshot, got %+v", env.Data)
		}
		if env.Data.TotalFindingsCount != 499 || env.Data.Pagination.TotalCount != 499 {
			t.Fatalf("total_findings_count=%d pagination.total_count=%d, want 499", env.Data.TotalFindingsCount, env.Data.Pagination.TotalCount)
		}
		if env.Data.Pagination.TotalCountAccuracy != "exact" {
			t.Fatalf("total_count_accuracy = %q, want exact", env.Data.Pagination.TotalCountAccuracy)
		}
	})

	for _, count := range []int{603, replatformingRollupsMaxScan} {
		t.Run(fmt.Sprintf("rows=%d", count), func(t *testing.T) {
			t.Parallel()
			var snapshotCalls, lastLimit, pagedCalls atomic.Int64
			env := postRollupsEnvelope(t, snapshotReplatformingRollupStore{
				rows:          makeRollupFindingRows(count),
				reportedCount: count,
				snapshotCalls: &snapshotCalls,
				lastLimit:     &lastLimit,
				pagedCalls:    &pagedCalls,
			})
			if got := snapshotCalls.Load(); got != 1 {
				t.Fatalf("snapshot calls = %d, want 1", got)
			}
			if got := pagedCalls.Load(); got != 0 {
				t.Fatalf("paged calls = %d, want 0", got)
			}
			if got := lastLimit.Load(); got != replatformingRollupsMaxScan+1 {
				t.Fatalf("snapshot limit = %d, want %d", got, replatformingRollupsMaxScan+1)
			}
			if env.Data.Truncated {
				t.Fatalf("expected truncated=false for %d rows", count)
			}
			if env.Data.RollupFindingsCount != count || env.Data.TotalFindingsCount != count {
				t.Fatalf("counts = (%d, %d), want (%d, %d)", env.Data.RollupFindingsCount, env.Data.TotalFindingsCount, count, count)
			}
			if env.Data.Pagination.TotalCountAccuracy != "exact" || env.Data.Pagination.TotalCount != count {
				t.Fatalf("pagination = %+v, want exact total %d", env.Data.Pagination, count)
			}
		})
	}
}

// BenchmarkReplatformingRollupsLoad is a synthetic in-memory fake-store
// benchmark measuring handler aggregation, slice-growth, and query-count
// overhead between the single-snapshot LIMIT 10001 reader (1 list call) and
// the multi-page OFFSET fallback (21 list calls including ceiling probe) over
// 10,025 findings. Live PostgreSQL SQL execution and index plans are measured
// separately via EXPLAIN (ANALYZE, BUFFERS) against Postgres 18.
func BenchmarkReplatformingRollupsLoad(b *testing.B) {
	rows := makeRollupFindingRows(replatformingRollupsMaxScan + 25)
	filter := ManagementFilter{
		AccountID: "123456789012",
		Limit:     10,
	}
	ctx := context.Background()

	b.Run("paged_offset_fallback", func(b *testing.B) {
		var listCalls atomic.Int64
		handler := &Handler{
			Profile: querycontract.ProfileProduction,
			Management: staleCeilingCountPagedRollupStore{
				pagedReplatformingRollupStore: pagedReplatformingRollupStore{rows: rows},
				reportedCount:                 len(rows),
				listCalls:                     &listCalls,
			},
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got, exceeded, _, err := handler.loadReplatformingRollupFindings(ctx, filter, len(rows), replatformingRollupsMaxScan)
			if err != nil || len(got) != replatformingRollupsMaxScan || !exceeded {
				b.Fatalf("unexpected result: len=%d exceeded=%v err=%v", len(got), exceeded, err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(listCalls.Load())/float64(b.N), "list_queries/op")
	})

	b.Run("single_snapshot_limit_10001", func(b *testing.B) {
		var snapshotCalls atomic.Int64
		handler := &Handler{
			Profile: querycontract.ProfileProduction,
			Management: snapshotReplatformingRollupStore{
				rows:          rows,
				reportedCount: len(rows),
				snapshotCalls: &snapshotCalls,
			},
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got, exceeded, _, err := handler.loadReplatformingRollupFindings(ctx, filter, len(rows), replatformingRollupsMaxScan)
			if err != nil || len(got) != replatformingRollupsMaxScan || !exceeded {
				b.Fatalf("unexpected result: len=%d exceeded=%v err=%v", len(got), exceeded, err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(snapshotCalls.Load())/float64(b.N), "list_queries/op")
	})
}
