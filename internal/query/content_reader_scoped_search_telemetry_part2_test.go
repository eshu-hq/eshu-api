// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// TestSearchEntityContentScopedRecordsErrorThroughChokepoint proves the entity
// chokepoint maps a store failure to the error outcome without changing the
// wrapped error the caller sees.
func TestSearchEntityContentScopedRecordsErrorThroughChokepoint(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	inst, err := telemetry.NewInstruments(meterProvider.Meter("test"))
	if err != nil {
		t.Fatalf("NewInstruments() error = %v", err)
	}
	storeErr := errors.New("connection refused")
	cr := NewContentReaderWithReadStore(&scopedSearchFakeStore{err: storeErr}).WithInstruments(inst)

	_, err = cr.searchEntityContentScoped(context.Background(), "search_entity_content_in_repos", "needle", "repo_id = $1", []any{"a\x1fneedle"}, 10, 0, false)
	if !errors.Is(err, storeErr) {
		t.Fatalf("searchEntityContentScoped() error = %v, want wrapped %v", err, storeErr)
	}
	var collected metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &collected); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	foundOutcome := ""
	for _, scope := range collected.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "eshu_dp_content_search_scoped_total" {
				continue
			}
			sum := m.Data.(metricdata.Sum[int64])
			for _, dp := range sum.DataPoints {
				if v, ok := dp.Attributes.Value("outcome"); ok {
					foundOutcome = v.AsString()
				}
			}
		}
	}
	if foundOutcome != "error" {
		t.Errorf("outcome label = %q, want error", foundOutcome)
	}
}

type recordingScopedGroupedStore struct {
	scopedSearchFakeStore
	queries []string
	args    [][]any
}

func (s *recordingScopedGroupedStore) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	s.queries = append(s.queries, query)
	s.args = append(s.args, args)
	return &scopedSearchFakeRows{rows: s.rows}, s.err
}

func TestSearchFilesGroupedScopedRecordsTelemetryAndExecMode(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		repoIDs   []string
		wantScope string
	}{
		{"single", []string{"repo-1"}, "single"},
		{"multi", []string{"repo-1", "repo-2"}, "multi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reader := sdkmetric.NewManualReader()
			meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			inst, err := telemetry.NewInstruments(meterProvider.Meter("test"))
			if err != nil {
				t.Fatalf("NewInstruments() error = %v", err)
			}
			store := &recordingScopedGroupedStore{
				scopedSearchFakeStore: scopedSearchFakeStore{
					rows: [][]any{{"repo-1", int64(3), nil}},
				},
			}
			cr := NewContentReaderWithReadStore(store).WithInstruments(inst)
			page, err := cr.searchFilesGroupedScoped(context.Background(), tc.repoIDs, "100%_val\\", 50, 0, false, "", "")
			if err != nil {
				t.Fatalf("searchFilesGroupedScoped() error = %v", err)
			}
			if len(page.Groups) != 1 || page.Groups[0].MatchCount != 3 {
				t.Fatalf("groups = %+v", page.Groups)
			}
			if len(store.queries) != 1 {
				t.Fatalf("queries count = %d, want 1", len(store.queries))
			}
			q := store.queries[0]
			if !strings.Contains(q, "content_lower LIKE '%' || lower($2) || '%'") || !strings.Contains(q, "repo_id = ANY(") {
				t.Fatalf("groupedScopedSQL missing expected shape: %s", q)
			}
			args := store.args[0]
			if len(args) < 5 {
				t.Fatalf("args = %#v, want leading pgx.QueryExecModeExec plus 4 binds", args)
			}
			if mode, ok := args[0].(pgx.QueryExecMode); !ok || mode != pgx.QueryExecModeExec {
				t.Fatalf("first arg = %T(%v), want pgx.QueryExecModeExec", args[0], args[0])
			}
			if got := args[2].(string); got != `100\%\_val\\` {
				t.Fatalf("escaped LIKE bind = %q, want 100\\%%\\_val\\\\", got)
			}
			var collected metricdata.ResourceMetrics
			if err := reader.Collect(context.Background(), &collected); err != nil {
				t.Fatalf("Collect() error = %v", err)
			}
			var gotOp, gotScope string
			for _, scope := range collected.ScopeMetrics {
				for _, m := range scope.Metrics {
					if m.Name != "eshu_dp_content_search_scoped_total" {
						continue
					}
					for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
						if v, ok := dp.Attributes.Value("operation"); ok {
							gotOp = v.AsString()
						}
						if v, ok := dp.Attributes.Value("scope_class"); ok {
							gotScope = v.AsString()
						}
					}
				}
			}
			if gotOp != "search_file_content_grouped_in_repos" || gotScope != tc.wantScope {
				t.Fatalf("telemetry labels operation=%q scope_class=%q, want search_file_content_grouped_in_repos/%q", gotOp, gotScope, tc.wantScope)
			}
		})
	}
}
