// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/repository"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// TestRepositoryContentFreshnessPolicy941 proves GET /api/v0/repositories/{id}/content
// stamps truth.freshness.observed_at from file.IndexedAt and marks snapshots
// older than DefaultSnapshotStaleAfter stale with missing_collector_completion.
// It lives in root package query where code_search.content_search is registered.
func TestRepositoryContentFreshnessPolicy941(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	makeMux := func(now time.Time) *http.ServeMux {
		h := &repository.Handler{
			Now: func() time.Time { return now },
			Neo4j: graph.FakeRepoGraphReader{
				RunSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
					return testutil.RepositoryStatsGraphRow(), nil
				},
			},
			Content: content.FakePortContentStore{
				Repositories: []querycontract.RepositoryCatalogEntry{testutil.RepositoryStatsCatalogEntry()},
				RepoFiles: []querycontract.FileContent{{
					RepoID:       "repo-1",
					RelativePath: "README.md",
					CommitSHA:    "abc123",
					Content:      "# hello\n",
					ContentHash:  "h1",
					LineCount:    1,
					Language:     "markdown",
					IndexedAt:    indexedAt,
				}},
			},
		}
		mux := http.NewServeMux()
		h.Mount(mux)
		return mux
	}

	call := func(mux *http.ServeMux) map[string]any {
		req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-1/content?path=README.md", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		var env map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return env["truth"].(map[string]any)["freshness"].(map[string]any)
	}

	fresh := call(makeMux(indexedAt.Add(2 * time.Hour)))
	if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-05-29T12:00:00Z" {
		t.Fatalf("recent content freshness = %v, want fresh at observed_at", fresh)
	}
	if _, ok := fresh["cause"]; ok {
		t.Fatalf("recent content freshness invented cause: %v", fresh)
	}

	stale := call(makeMux(indexedAt.Add(60 * 24 * time.Hour)))
	if stale["state"] != "stale" || stale["observed_at"] != "2026-05-29T12:00:00Z" || stale["cause"] != "missing_collector_completion" {
		t.Fatalf("stale content freshness = %v, want stale + missing_collector_completion", stale)
	}
	if stale["next_check"] == nil {
		t.Fatalf("stale content freshness missing next_check: %v", stale)
	}
}
