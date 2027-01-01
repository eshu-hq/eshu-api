// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestSearchFileContentScopedUsesContentLowerExecModeAndBoundedLateral proves
// #13451: single-repo and multi-repo file content searches must:
//  1. Match on content_lower LIKE '%' || lower($2) || '%' so Postgres can use
//     the content_lower trigram index and never detoast raw content on misses.
//  2. Pass pgx.QueryExecModeExec so pgx does not cache a generic plan that
//     scans the corpus-wide trigram index for a single repository.
//  3. Apply ORDER BY + LIMIT/OFFSET inside a bounded subquery/CTE before
//     evaluating the LATERAL snippet/line derivation so only <= LIMIT rows are
//     detoasted for match_snippet and match_line.
func TestSearchFileContentScopedUsesContentLowerExecModeAndBoundedLateral(t *testing.T) {
	t.Parallel()

	t.Run("single repo SearchFiles", func(t *testing.T) {
		t.Parallel()
		store := &recordingScopedGroupedStore{
			scopedSearchFakeStore: scopedSearchFakeStore{
				rows: [][]any{{"repo-js", "src/router.js", "sha1", "", "hash1", 42, "javascript", "", "const router = express.Router()", int64(3), nil}},
			},
		}
		cr := NewContentReaderWithReadStore(store)
		results, err := cr.SearchFiles(context.Background(), "repo-js", nil, "router", 50, 0)
		if err != nil {
			t.Fatalf("SearchFiles() error = %v", err)
		}
		if len(results) != 1 || results[0].RelativePath != "src/router.js" {
			t.Fatalf("results = %+v, want 1 row for src/router.js", results)
		}
		if len(store.queries) != 1 {
			t.Fatalf("queries count = %d, want 1", len(store.queries))
		}
		q := store.queries[0]
		if strings.Contains(q, "content ILIKE") {
			t.Fatalf("single-repo SearchFiles must not use unindexed content ILIKE:\n%s", q)
		}
		if !strings.Contains(q, "content_lower LIKE '%' || lower($2) || '%'") {
			t.Fatalf("single-repo SearchFiles must use content_lower LIKE predicate:\n%s", q)
		}
		if !strings.Contains(q, "WITH matched AS") {
			t.Fatalf("single-repo SearchFiles must bound LIMIT/OFFSET in WITH matched AS before LATERAL:\n%s", q)
		}
		matchedIdx := strings.Index(q, "LIMIT $4 OFFSET $5")
		lateralIdx := strings.Index(q, "LATERAL")
		if matchedIdx < 0 || lateralIdx < 0 || matchedIdx > lateralIdx {
			t.Fatalf("LIMIT/OFFSET must precede LATERAL snippet evaluation:\n%s", q)
		}
		args := store.args[0]
		if len(args) < 6 {
			t.Fatalf("args = %#v, want leading pgx.QueryExecModeExec plus 5 binds", args)
		}
		if mode, ok := args[0].(pgx.QueryExecMode); !ok || mode != pgx.QueryExecModeExec {
			t.Fatalf("first arg = %T(%v), want pgx.QueryExecModeExec", args[0], args[0])
		}
	})

	t.Run("multi repo SearchFiles", func(t *testing.T) {
		t.Parallel()
		store := &recordingScopedGroupedStore{
			scopedSearchFakeStore: scopedSearchFakeStore{
				rows: [][]any{{"repo-a", "src/router.js", "sha1", "", "hash1", 10, "javascript", "", "router", int64(1), nil}},
			},
		}
		cr := NewContentReaderWithReadStore(store)
		_, err := cr.SearchFiles(context.Background(), "", []string{"repo-a", "repo-b"}, "router", 20, 0)
		if err != nil {
			t.Fatalf("SearchFiles(multi) error = %v", err)
		}
		q := store.queries[0]
		if strings.Contains(q, "content ILIKE") || !strings.Contains(q, "content_lower LIKE '%' || lower($2) || '%'") {
			t.Fatalf("multi-repo SearchFiles SQL missing content_lower LIKE:\n%s", q)
		}
		if mode, ok := store.args[0][0].(pgx.QueryExecMode); !ok || mode != pgx.QueryExecModeExec {
			t.Fatalf("multi-repo first arg = %T(%v), want pgx.QueryExecModeExec", store.args[0][0], store.args[0][0])
		}
	})

	t.Run("unpaged SearchFileContent", func(t *testing.T) {
		t.Parallel()
		store := &recordingScopedGroupedStore{
			scopedSearchFakeStore: scopedSearchFakeStore{
				rows: [][]any{{"repo-js", "src/router.js", "sha1", "", "hash1", 42, "javascript", "", nil}},
			},
		}
		cr := NewContentReaderWithReadStore(store)
		_, err := cr.SearchFileContent(context.Background(), "repo-js", "router", 25)
		if err != nil {
			t.Fatalf("SearchFileContent() error = %v", err)
		}
		q := store.queries[0]
		if strings.Contains(q, "content ILIKE") || !strings.Contains(q, "content_lower LIKE '%' || lower($2) || '%'") {
			t.Fatalf("SearchFileContent SQL missing content_lower LIKE:\n%s", q)
		}
		if mode, ok := store.args[0][0].(pgx.QueryExecMode); !ok || mode != pgx.QueryExecModeExec {
			t.Fatalf("SearchFileContent first arg = %T(%v), want pgx.QueryExecModeExec", store.args[0][0], store.args[0][0])
		}
	})
}
