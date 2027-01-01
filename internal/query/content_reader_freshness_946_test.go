// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/entity"
)

// TestContentReaderIndexedAtPropagation946 proves the real ContentReader SQL
// scanners populate IndexedAt (in UTC) for GetEntityContent,
// GetEntityContentInRepositories, SearchEntityNames, SearchCodeCandidates,
// SearchEntityContent, SearchEntities, SearchFiles, SearchFileContent, and
// SearchFilesGrouped (#946).
func TestContentReaderIndexedAtPropagation946(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 5, 29, 12, 34, 56, 0, time.UTC)

	entityCols := []string{
		"entity_id", "repo_id", "relative_path", "entity_type", "entity_name",
		"start_line", "end_line", "language", "source_cache", "metadata", "indexed_at",
	}
	entityRow := []driver.Value{
		"e1", "repo-1", "a.go", "Function", "HandleOrder",
		int64(1), int64(5), "go", "func HandleOrder() {}", []byte(`{}`), indexedAt,
	}

	t.Run("GetEntityContent and GetEntityContentInRepositories", func(t *testing.T) {
		t.Parallel()
		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{columns: entityCols, rows: [][]driver.Value{entityRow}},
			{columns: entityCols, rows: [][]driver.Value{entityRow}},
		})
		cr := NewContentReader(db)
		got, err := cr.GetEntityContent(context.Background(), "e1")
		if err != nil || got == nil || !got.IndexedAt.Equal(indexedAt) {
			t.Fatalf("GetEntityContent = %+v, err=%v; want IndexedAt=%v", got, err, indexedAt)
		}
		gotScoped, err := cr.GetEntityContentInRepositories(context.Background(), "e1", []string{"repo-1"})
		if err != nil || gotScoped == nil || !gotScoped.IndexedAt.Equal(indexedAt) {
			t.Fatalf("GetEntityContentInRepositories = %+v, err=%v; want IndexedAt=%v", gotScoped, err, indexedAt)
		}
	})

	t.Run("SearchEntityNames", func(t *testing.T) {
		t.Parallel()
		cols := append(append([]string(nil), entityCols[:10]...), "repo_name", "indexed_at")
		row := append(append([]driver.Value(nil), entityRow[:10]...), "Repo One", indexedAt)
		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{columns: cols, rows: [][]driver.Value{row}},
		})
		rows, err := NewContentReader(db).SearchEntityNames(context.Background(), entity.EntityNameSearch{
			Name: "HandleOrder", Match: entity.EntityNameMatchExact, Scope: entity.EntityNameScopeAll, Limit: 5,
		})
		if err != nil || len(rows) != 1 || !rows[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchEntityNames = %+v, err=%v; want IndexedAt=%v", rows, err, indexedAt)
		}
	})

	t.Run("SearchCodeCandidates and SearchEntities and SearchEntityContent", func(t *testing.T) {
		t.Parallel()
		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{columns: entityCols, rows: [][]driver.Value{entityRow}},
			{columns: entityCols, rows: [][]driver.Value{entityRow}},
			{columns: entityCols, rows: [][]driver.Value{entityRow}},
			{columns: entityCols, rows: [][]driver.Value{entityRow}},
		})
		cr := NewContentReader(db)
		names, sources, err := cr.SearchCodeCandidates(context.Background(), "repo-1", "HandleOrder", "go", 5, false)
		if err != nil || len(names) != 1 || !names[0].IndexedAt.Equal(indexedAt) || len(sources) != 1 || !sources[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchCodeCandidates = (%+v, %+v), err=%v; want IndexedAt=%v", names, sources, err, indexedAt)
		}
		paged, err := cr.SearchEntities(context.Background(), "repo-1", nil, "HandleOrder", 5, 0)
		if err != nil || len(paged) != 1 || !paged[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchEntities = %+v, err=%v; want IndexedAt=%v", paged, err, indexedAt)
		}
		src, err := cr.SearchEntityContent(context.Background(), "repo-1", "HandleOrder", 5)
		if err != nil || len(src) != 1 || !src[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchEntityContent = %+v, err=%v; want IndexedAt=%v", src, err, indexedAt)
		}
	})

	t.Run("SearchFiles and SearchFileContent and SearchFilesGrouped", func(t *testing.T) {
		t.Parallel()
		fileScopedCols := []string{
			"repo_id", "relative_path", "commit_sha", "content", "content_hash",
			"line_count", "language", "artifact_type", "match_snippet", "match_line", "indexed_at",
		}
		fileCols := []string{
			"repo_id", "relative_path", "commit_sha", "content", "content_hash",
			"line_count", "language", "artifact_type", "indexed_at",
		}
		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{columns: fileScopedCols, rows: [][]driver.Value{{"repo-1", "a.go", "sha", "", "h1", int64(5), "go", "source", "HandleOrder", int64(1), indexedAt}}},
			{columns: fileCols, rows: [][]driver.Value{{"repo-1", "a.go", "sha", "", "h1", int64(5), "go", "source", indexedAt}}},
			{columns: []string{"repo_id", "match_count", "last_indexed_at"}, rows: [][]driver.Value{{"repo-1", int64(2), indexedAt}}},
		})
		cr := NewContentReader(db)
		files, err := cr.SearchFiles(context.Background(), "repo-1", nil, "HandleOrder", 5, 0)
		if err != nil || len(files) != 1 || !files[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchFiles = %+v, err=%v; want IndexedAt=%v", files, err, indexedAt)
		}
		unpaged, err := cr.SearchFileContent(context.Background(), "repo-1", "HandleOrder", 5)
		if err != nil || len(unpaged) != 1 || !unpaged[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchFileContent = %+v, err=%v; want IndexedAt=%v", unpaged, err, indexedAt)
		}
		grouped, err := cr.searchFilesGroupedScoped(context.Background(), []string{"repo-1"}, "HandleOrder", 5, 0, false, "", "")
		if err != nil || len(grouped.Groups) != 1 || !grouped.Groups[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("searchFilesGroupedScoped = %+v, err=%v; want IndexedAt=%v", grouped, err, indexedAt)
		}
	})
}
