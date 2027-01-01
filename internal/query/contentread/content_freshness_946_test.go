// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

type contentSearchFreshnessStore946 struct {
	content.FakePortContentStore
	files    []querycontract.FileContent
	groups   []querycontract.RepoContentMatchGroup
	entities []querycontract.EntityContent
	entity   *querycontract.EntityContent
}

func (s contentSearchFreshnessStore946) GetEntityContent(context.Context, string) (*querycontract.EntityContent, error) {
	return s.entity, nil
}

func (s contentSearchFreshnessStore946) SearchFiles(context.Context, string, []string, string, int, int) ([]querycontract.FileContent, error) {
	return s.files, nil
}

func (s contentSearchFreshnessStore946) SearchEntities(context.Context, string, []string, string, int, int) ([]querycontract.EntityContent, error) {
	return s.entities, nil
}

func (s contentSearchFreshnessStore946) SearchFilesUnscoped(context.Context, string, int, int, string, string, int, string, string) (querycontract.FileSearchPage, error) {
	return querycontract.FileSearchPage{Files: s.files}, nil
}

func (s contentSearchFreshnessStore946) SearchFilesUnordered(context.Context, string, int, int, bool, string, string) (querycontract.FileSearchPage, error) {
	return querycontract.FileSearchPage{Files: s.files}, nil
}

func (s contentSearchFreshnessStore946) SearchFilesGrouped(context.Context, []string, string, int, int, int, bool, string, string) (querycontract.FileSearchGroupPage, error) {
	return querycontract.FileSearchGroupPage{Groups: s.groups}, nil
}

func (s contentSearchFreshnessStore946) SearchEntitiesUnscoped(context.Context, string, int, int, querycontract.SearchCursor, int, bool, bool) (querycontract.EntitySearchPage, error) {
	return querycontract.EntitySearchPage{Entities: s.entities}, nil
}

type fakeEntityWindowScorer946 struct{}

func (fakeEntityWindowScorer946) RerankFiles(_ context.Context, _ string, _ string, rows []querycontract.FileContent) ([]querycontract.FileContent, bool) {
	return rows, false
}

func (fakeEntityWindowScorer946) RerankEntities(_ context.Context, _ string, _ string, rows []querycontract.EntityContent) ([]querycontract.EntityContent, bool) {
	return rows, false
}

func (fakeEntityWindowScorer946) CanScoreWindow() bool { return true }

func (fakeEntityWindowScorer946) ScoreEntityWindow(_ context.Context, _, _ string, rows []querycontract.EntityContent) (map[string]float64, error) {
	scores := make(map[string]float64, len(rows))
	for i, row := range rows {
		scores[row.EntityID] = float64(len(rows) - i)
	}
	return scores, nil
}

// TestContentReadEntityAndSearchFreshnessPolicy946 proves #946 item 1 and item 3:
// readEntity, searchFiles (scoped, unscoped ordered, unscoped unordered), and
// searchEntities (scoped, unscoped ordered, unscoped unordered, rank walk)
// stamp truth.freshness.observed_at from the returned rows' indexed_at and keep
// fresh without inventing missing_collector_completion on quiet aged repos.
func TestContentReadEntityAndSearchFreshnessPolicy946(t *testing.T) {
	t.Parallel()
	older := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 5, 29, 12, 34, 56, 0, time.UTC)

	entity := querycontract.EntityContent{
		EntityID:     "ent-2",
		RepoID:       "repository:r_1",
		RelativePath: "main.go",
		EntityType:   "Function",
		EntityName:   "HandleOrder",
		StartLine:    10,
		EndLine:      25,
		Language:     "go",
		SourceCache:  "func HandleOrder() {}",
		IndexedAt:    newest,
	}
	store := contentSearchFreshnessStore946{
		FakePortContentStore: content.FakePortContentStore{
			Repositories: []querycontract.RepositoryCatalogEntry{{ID: "repository:r_1", Name: "r_1"}},
		},
		entity: &entity,
		files: []querycontract.FileContent{
			{RepoID: "repository:r_1", RelativePath: "a.go", ContentHash: "h1", LineCount: 5, Language: "go", IndexedAt: older},
			{RepoID: "repository:r_1", RelativePath: "b.go", ContentHash: "h2", LineCount: 8, Language: "go", IndexedAt: newest},
		},
		groups: []querycontract.RepoContentMatchGroup{
			{RepoID: "repository:r_0", MatchCount: 1, IndexedAt: older},
			{RepoID: "repository:r_1", MatchCount: 2, IndexedAt: newest},
		},
		entities: []querycontract.EntityContent{
			{EntityID: "ent-1", RepoID: "repository:r_1", RelativePath: "a.go", EntityType: "Function", EntityName: "Older", StartLine: 1, EndLine: 5, SourceCache: "HandleOrder", IndexedAt: older},
			entity,
		},
	}

	mux := http.NewServeMux()
	(&ContentHandler{Content: store, HybridRanker: fakeEntityWindowScorer946{}}).Mount(mux)

	cases := []struct {
		name string
		path string
		body string
	}{
		{"readEntity", "/api/v0/content/entities/read", `{"entity_id":"ent-2"}`},
		{"searchFiles scoped", "/api/v0/content/files/search", `{"repo_id":"repository:r_1","query":"HandleOrder","limit":10}`},
		{"searchFiles unscoped ordered", "/api/v0/content/files/search", `{"query":"HandleOrder","limit":10}`},
		{"searchFiles unscoped unordered", "/api/v0/content/files/search", `{"query":"HandleOrder","limit":10,"order":"unordered"}`},
		{"searchFiles grouped", "/api/v0/content/files/search", `{"query":"HandleOrder","limit":10,"group_by":"repo_id"}`},
		{"searchEntities scoped", "/api/v0/content/entities/search", `{"repo_id":"repository:r_1","query":"HandleOrder","limit":10}`},
		{"searchEntities unscoped ordered", "/api/v0/content/entities/search", `{"query":"HandleOrder","limit":10}`},
		{"searchEntities unscoped unordered", "/api/v0/content/entities/search", `{"query":"HandleOrder","limit":10,"order":"unordered"}`},
		{"searchEntities rank walk", "/api/v0/content/entities/search", `{"repo_id":"repository:r_1","query":"HandleOrder","limit":10,"rank_cursor":"start"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d; body = %s", tc.name, rec.Code, rec.Body.String())
			}
			var env map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode: %v", err)
			}
			fresh := env["truth"].(map[string]any)["freshness"].(map[string]any)
			if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-05-29T12:34:56Z" {
				t.Fatalf("%s freshness = %v, want fresh at newest indexed_at", tc.name, fresh)
			}
			if _, ok := fresh["cause"]; ok {
				t.Fatalf("%s invented cause: %v", tc.name, fresh)
			}
			if _, ok := fresh["next_check"]; ok {
				t.Fatalf("%s attached next_check to fresh answer: %v", tc.name, fresh)
			}
		})
	}
}
