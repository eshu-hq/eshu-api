// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// serveEnvelope941 serves one repository route with the truth envelope and
// returns the decoded truth.freshness block.
func serveEnvelope941(t *testing.T, mux *http.ServeMux, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Accept", "application/eshu.envelope+json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("%s status = %d, want %d; body = %s", path, got, want, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	truth, ok := body["truth"].(map[string]any)
	if !ok {
		t.Fatalf("%s truth = %T, want envelope map; body = %s", path, body["truth"], w.Body.String())
	}
	fresh, ok := truth["freshness"].(map[string]any)
	if !ok {
		t.Fatalf("%s truth.freshness = %T, want map", path, truth["freshness"])
	}
	return fresh
}

func coverageHandler941(indexedAt time.Time, available bool) *Handler {
	return coverageHandlerNow941(indexedAt, available, indexedAt.Add(time.Hour))
}

func coverageHandlerNow941(indexedAt time.Time, available bool, now time.Time) *Handler {
	coverage := querycontract.RepositoryContentCoverage{Available: available}
	if available {
		coverage.FileCount = 42
		coverage.EntityCount = 7
		coverage.FileIndexedAt = indexedAt.Add(-time.Minute)
		coverage.EntityIndexedAt = indexedAt
		coverage.Languages = []querycontract.RepositoryLanguageCount{{Language: "go", FileCount: 42}}
		coverage.EntityTypes = []querycontract.RepositoryEntityTypeCount{{EntityType: "Function", Count: 7}}
	}
	return &Handler{
		Now: func() time.Time { return now },
		Neo4j: graph.FakeRepoGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, _ map[string]any) (map[string]any, error) {
				if strings.Contains(cypher, "count(DISTINCT e)") {
					return nil, nil
				}
				return testutil.RepositoryStatsGraphRow(), nil
			},
			RunFn: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
				return nil, nil
			},
		},
		Content: content.FakePortContentStore{
			Coverage:     coverage,
			Repositories: []querycontract.RepositoryCatalogEntry{testutil.RepositoryStatsCatalogEntry()},
		},
	}
}

// TestRepositoryStatsAndStoryFreshnessObservedAt proves #941: the stats
// (get_repo_summary / get_repository_stats) and story envelopes carry
// truth.freshness.observed_at from the already-loaded content coverage
// timestamps, with no extra reads.
func TestRepositoryStatsAndStoryFreshnessObservedAt(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	for _, path := range []string{
		"/api/v0/repositories/repo-1/stats",
		"/api/v0/repositories/repo-1/story",
	} {
		mux := http.NewServeMux()
		coverageHandler941(indexedAt, true).Mount(mux)
		fresh := serveEnvelope941(t, mux, path)
		if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-05-29T12:00:00Z" {
			t.Fatalf("%s freshness = %v, want fresh at content_last_indexed_at", path, fresh)
		}
		if _, ok := fresh["cause"]; ok {
			t.Fatalf("%s freshness carries an invented cause: %v", path, fresh)
		}
	}
}

// TestRepositoryStatsFreshnessOmitsObservedAtWithoutCoverage proves the
// additive contract: without loaded coverage evidence the envelope keeps its
// prior shape (fresh, no observed_at, no cause).
// TestRepositoryStatsAndStoryFreshnessStaleWhenSnapshotOld941 proves #941
// Part 2: a 2-month-old content snapshot reports stale on stats and story.
func TestRepositoryStatsAndStoryFreshnessStaleWhenSnapshotOld941(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, path := range []string{
		"/api/v0/repositories/repo-1/stats",
		"/api/v0/repositories/repo-1/story",
	} {
		mux := http.NewServeMux()
		coverageHandlerNow941(indexedAt, true, now).Mount(mux)
		fresh := serveEnvelope941(t, mux, path)
		if fresh["state"] != "stale" || fresh["observed_at"] != "2026-10-30T20:13:20Z" {
			t.Fatalf("%s freshness = %v, want stale at content_last_indexed_at", path, fresh)
		}
		if _, ok := fresh["cause"]; ok {
			t.Fatalf("%s stale by age carries invented cause: %v", path, fresh)
		}
	}
}

func TestRepositoryStatsFreshnessOmitsObservedAtWithoutCoverage(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	coverageHandler941(time.Time{}, false).Mount(mux)
	fresh := serveEnvelope941(t, mux, "/api/v0/repositories/repo-1/stats")
	if fresh["state"] != "fresh" {
		t.Fatalf("freshness = %v, want fresh state preserved", fresh)
	}
	if _, ok := fresh["observed_at"]; ok {
		t.Fatalf("freshness carries observed_at without coverage evidence: %v", fresh)
	}
}
