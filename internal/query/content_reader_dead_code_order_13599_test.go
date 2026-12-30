// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/query/codeshaping"
)

type captureDeadCodeReadStore struct {
	db.ReadStore
	queries []string
}

type emptyDeadCodeRows struct{}

func (emptyDeadCodeRows) Next() bool        { return false }
func (emptyDeadCodeRows) Scan(...any) error { return nil }
func (emptyDeadCodeRows) Err() error        { return nil }
func (emptyDeadCodeRows) Close() error      { return nil }

type emptyDeadCodeRow struct{}

func (emptyDeadCodeRow) Scan(...any) error { return nil }

func (s *captureDeadCodeReadStore) QueryContext(_ context.Context, query string, _ ...any) (db.Rows, error) {
	s.queries = append(s.queries, query)
	return emptyDeadCodeRows{}, nil
}

func (s *captureDeadCodeReadStore) QueryRowContext(_ context.Context, query string, _ ...any) db.Row {
	s.queries = append(s.queries, query)
	return emptyDeadCodeRow{}
}

// TestDeadCodeCandidateRowsUsesIndexAlignedOrder guards #13599 / #961:
// under plan_cache_mode=force_generic_plan, scoped reads align ORDER BY with
// content_entities_repo_language_type_path_idx (repo_id, language, entity_type,
// relative_path, start_line, entity_name) and unscoped reads align with
// content_entities_language_type_path_idx so PostgreSQL uses Incremental Sort
// and stops at LIMIT rows instead of full-sorting 100k+ functions.
func TestDeadCodeCandidateRowsUsesIndexAlignedOrder(t *testing.T) {
	t.Parallel()

	t.Run("repo_scoped", func(t *testing.T) {
		t.Parallel()
		recorder := &captureDeadCodeReadStore{}
		cr := NewContentReaderWithReadStore(recorder)
		if _, err := cr.DeadCodeCandidateRows(context.Background(), codeshaping.DeadCodeCandidateQuery{
			RepoID: "repository:r_example",
			Label:  "Function",
			Limit:  100,
		}); err != nil {
			t.Fatalf("DeadCodeCandidateRows: %v", err)
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("queries = %d, want 1", len(recorder.queries))
		}
		want := "ORDER BY repo_id, language, entity_type, relative_path, start_line, entity_name, entity_id"
		if !strings.Contains(recorder.queries[0], want) {
			t.Fatalf("scoped DeadCodeCandidateRows must order by %q:\n%s", want, recorder.queries[0])
		}
	})

	t.Run("unscoped", func(t *testing.T) {
		t.Parallel()
		recorder := &captureDeadCodeReadStore{}
		cr := NewContentReaderWithReadStore(recorder)
		if _, err := cr.DeadCodeCandidateRows(context.Background(), codeshaping.DeadCodeCandidateQuery{
			Label: "Function",
			Limit: 100,
		}); err != nil {
			t.Fatalf("DeadCodeCandidateRows: %v", err)
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("queries = %d, want 1", len(recorder.queries))
		}
		want := "ORDER BY language, entity_type, relative_path, start_line, entity_name, entity_id"
		if !strings.Contains(recorder.queries[0], want) {
			t.Fatalf("unscoped DeadCodeCandidateRows must order by %q:\n%s", want, recorder.queries[0])
		}
	})
}
