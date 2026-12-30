// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"database/sql/driver"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// TestContentReaderFreshnessIndexedAt941 pins the #941 production reads: the
// single-file read, the symbol fast path, and its name fallback each select
// indexed_at so handlers can stamp truth.freshness.observed_at without a
// second query. Each result set is served strictly in order, so a missing or
// extra statement fails the read.
func TestContentReaderFreshnessIndexedAt941(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 12, 30, 11, 0, 0, 0, time.UTC)

	db := openContentReaderTestDB(t, []contentReaderQueryResult{{
		columns: []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type", "indexed_at"},
		rows:    [][]driver.Value{{"repo-1", "src/app.go", "abc", "package app\n", "h", int64(1), "go", "", indexedAt}},
	}})
	file, err := NewContentReader(db).GetFileContent(t.Context(), "repo-1", "src/app.go")
	if err != nil {
		t.Fatalf("GetFileContent() error = %v", err)
	}
	if file == nil || !file.IndexedAt.Equal(indexedAt) {
		t.Fatalf("GetFileContent() = %+v, want IndexedAt %v", file, indexedAt)
	}

	entityCols := []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata", "indexed_at"}
	entityRow := []driver.Value{"e1", "repo-1", "src/app.go", "Function", "Handle", int64(1), int64(3), "go", "", []byte(`{}`), indexedAt}

	db = openContentReaderTestDB(t, []contentReaderQueryResult{{columns: entityCols, rows: [][]driver.Value{entityRow}}})
	symbols, err := NewContentReader(db).SearchSymbols(t.Context(),
		codequery.SymbolSearchRequest{Symbol: "Handle", RepoID: "repo-1", Limit: 5})
	if err != nil {
		t.Fatalf("SearchSymbols() error = %v", err)
	}
	if len(symbols) != 1 || !symbols[0].IndexedAt.Equal(indexedAt) {
		t.Fatalf("SearchSymbols() = %+v, want one entity at %v", symbols, indexedAt)
	}

	db = openContentReaderTestDB(t, []contentReaderQueryResult{{columns: entityCols, rows: [][]driver.Value{entityRow}}})
	named, err := NewContentReader(db).SearchEntitiesByName(t.Context(), "repo-1", "", "Handle", 5)
	if err != nil {
		t.Fatalf("SearchEntitiesByName() error = %v", err)
	}
	if len(named) != 1 || !named[0].IndexedAt.Equal(indexedAt) {
		t.Fatalf("SearchEntitiesByName() = %+v, want one entity at %v", named, indexedAt)
	}
}

// TestContentReaderFreshnessNullIndexedAt941 pins that a NULL indexed_at
// scans to the zero time on each #941 read, so handlers keep the default
// fresh shape instead of stamping an invented instant.
func TestContentReaderFreshnessNullIndexedAt941(t *testing.T) {
	t.Parallel()

	db := openContentReaderTestDB(t, []contentReaderQueryResult{{
		columns: []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type", "indexed_at"},
		rows:    [][]driver.Value{{"repo-1", "src/app.go", "abc", "package app\n", "h", int64(1), "go", "", nil}},
	}})
	file, err := NewContentReader(db).GetFileContent(t.Context(), "repo-1", "src/app.go")
	if err != nil {
		t.Fatalf("GetFileContent() error = %v", err)
	}
	if file == nil || !file.IndexedAt.IsZero() {
		t.Fatalf("GetFileContent() = %+v, want zero IndexedAt for NULL", file)
	}

	entityCols := []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata", "indexed_at"}
	entityRow := []driver.Value{"e1", "repo-1", "src/app.go", "Function", "Handle", int64(1), int64(3), "go", "", []byte(`{}`), nil}

	db = openContentReaderTestDB(t, []contentReaderQueryResult{{columns: entityCols, rows: [][]driver.Value{entityRow}}})
	symbols, err := NewContentReader(db).SearchSymbols(t.Context(),
		codequery.SymbolSearchRequest{Symbol: "Handle", RepoID: "repo-1", Limit: 5})
	if err != nil {
		t.Fatalf("SearchSymbols() error = %v", err)
	}
	if len(symbols) != 1 || !symbols[0].IndexedAt.IsZero() {
		t.Fatalf("SearchSymbols() = %+v, want zero IndexedAt for NULL", symbols)
	}

	db = openContentReaderTestDB(t, []contentReaderQueryResult{{columns: entityCols, rows: [][]driver.Value{entityRow}}})
	named, err := NewContentReader(db).SearchEntitiesByName(t.Context(), "repo-1", "", "Handle", 5)
	if err != nil {
		t.Fatalf("SearchEntitiesByName() error = %v", err)
	}
	if len(named) != 1 || !named[0].IndexedAt.IsZero() {
		t.Fatalf("SearchEntitiesByName() = %+v, want zero IndexedAt for NULL", named)
	}
}
