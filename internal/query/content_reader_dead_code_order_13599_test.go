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

// TestDeadCodeCandidateRowsUsesRepoPathStartIndexOrder guards #13599:
// ordering by (repo_id, relative_path, start_line, entity_id) matches
// content_entities_repo_path_start_idx for LIMIT early-stop instead of sorting
// 100k+ functions per large repository on entity_name.
func TestDeadCodeCandidateRowsUsesRepoPathStartIndexOrder(t *testing.T) {
	t.Parallel()

	recorder := &captureDeadCodeReadStore{}
	cr := NewContentReaderWithReadStore(recorder)
	if _, err := cr.DeadCodeCandidateRows(context.Background(), codeshaping.DeadCodeCandidateQuery{
		RepoID: "repository:r_008329d6",
		Label:  "Function",
		Limit:  100,
	}); err != nil {
		t.Fatalf("DeadCodeCandidateRows: %v", err)
	}
	if len(recorder.queries) != 1 {
		t.Fatalf("queries = %d, want 1", len(recorder.queries))
	}
	if !strings.Contains(recorder.queries[0], "ORDER BY repo_id, relative_path, start_line, entity_id") {
		t.Fatalf("DeadCodeCandidateRows must order by repo_id, relative_path, start_line, entity_id:\n%s", recorder.queries[0])
	}
}
