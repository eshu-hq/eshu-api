// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package unscoped_test

import (
	"context"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/search/unscoped"
)

// TestUnscopedFastPathsPopulateIndexedAt946 proves the unscoped grouped,
// unordered file, and unordered entity fast paths scan indexed_at into their
// returned rows so handlers stamp truth.freshness.observed_at (#946).
func TestUnscopedFastPathsPopulateIndexedAt946(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 5, 29, 12, 34, 56, 0, time.UTC)

	t.Run("SearchGrouped", func(t *testing.T) {
		t.Parallel()
		fdb := newFastPathFakeDB([][]any{{"repo-a", int64(3), indexedAt}})
		s := &unscoped.Searcher{Store: fdb, Budget: 2000 * ms, Now: fdb.clock.Now, Logger: quietLogger}
		page, err := s.SearchGrouped(context.Background(), "terraform", 10, 0)
		if err != nil || len(page.Groups) != 1 || !page.Groups[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchGrouped = %+v, err=%v; want IndexedAt=%v", page, err, indexedAt)
		}
	})

	t.Run("SearchUnordered", func(t *testing.T) {
		t.Parallel()
		fdb := newFastPathFakeDB([][]any{
			{"repo-a", "a.tf", "sha1", "", "h1", int64(10), "hcl", "config", indexedAt},
		})
		s := &unscoped.Searcher{Store: fdb, Budget: 2000 * ms, Now: fdb.clock.Now, Logger: quietLogger}
		page, err := s.SearchUnordered(context.Background(), "terraform", 10)
		if err != nil || len(page.Files) != 1 || !page.Files[0].IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchUnordered = %+v, err=%v; want IndexedAt=%v", page, err, indexedAt)
		}
	})

	t.Run("SearchEntitiesUnordered", func(t *testing.T) {
		t.Parallel()
		fdb := newFastPathFakeDB([][]any{
			{"entity-1", "repo-a", "main.go", "Function", "Run", int64(1), int64(5), "go", "func Run() {}", []byte(`{}`), indexedAt},
		})
		s := &unscoped.Searcher{Store: fdb, Budget: 2000 * ms, Now: fdb.clock.Now, Logger: quietLogger}
		page, err := s.SearchEntitiesUnordered(context.Background(), "terraform", 10, unscoped.SearchOptions{})
		if err != nil || len(page.Hits) != 1 || !page.Hits[0].Entity.IndexedAt.Equal(indexedAt) {
			t.Fatalf("SearchEntitiesUnordered = %+v, err=%v; want IndexedAt=%v", page, err, indexedAt)
		}
	})
}
