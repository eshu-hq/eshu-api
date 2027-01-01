// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/entity"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

type codeSearchFreshnessStore946 struct {
	content.FakePortContentStore
	entities []EntityContent
}

func (s codeSearchFreshnessStore946) SearchEntityNames(context.Context, entity.EntityNameSearch) ([]EntityContent, error) {
	return s.entities, nil
}

func (s codeSearchFreshnessStore946) SearchCodeCandidates(context.Context, string, string, string, int, bool) ([]EntityContent, []EntityContent, error) {
	return s.entities, nil, nil
}

func (s codeSearchFreshnessStore946) SearchEntitiesByName(context.Context, string, string, string, int) ([]EntityContent, error) {
	return s.entities[:1], nil
}

type emptyGraphQuery946 struct{}

func (emptyGraphQuery946) Run(context.Context, string, map[string]any) ([]map[string]any, error) {
	return nil, nil
}

func (emptyGraphQuery946) RunSingle(context.Context, string, map[string]any) (map[string]any, error) {
	return nil, nil
}

func (s codeSearchFreshnessStore946) SearchEntityContent(context.Context, string, string, int) ([]EntityContent, error) {
	return s.entities[1:], nil
}

// TestCodeSearchFreshnessPolicy946 proves #946 item 1 and item 3 on
// POST /api/v0/code/search: global name search, repository-scoped content
// fallback (both SearchCodeCandidates and SearchEntitiesByName+SearchEntityContent),
// and content-lane rank_cursor walks all stamp truth.freshness.observed_at from
// content_entities.indexed_at without fabricating missing_collector_completion
// on quiet aged Git repositories.
func TestCodeSearchFreshnessPolicy946(t *testing.T) {
	t.Parallel()
	older := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 5, 29, 12, 34, 56, 0, time.UTC)

	store := codeSearchFreshnessStore946{
		FakePortContentStore: content.FakePortContentStore{
			Repositories: []querycontract.RepositoryCatalogEntry{{ID: "repo-1", Name: "repo-1"}},
		},
		entities: []EntityContent{
			{EntityID: "e1", RepoID: "repo-1", RelativePath: "a.go", EntityType: "Function", EntityName: "HandleOrder", StartLine: 1, EndLine: 5, Language: "go", SourceCache: "func HandleOrder() {}", IndexedAt: older},
			{EntityID: "e2", RepoID: "repo-1", RelativePath: "b.go", EntityType: "Function", EntityName: "HandleOrderRetry", StartLine: 10, EndLine: 20, Language: "go", SourceCache: "func HandleOrderRetry() {}", IndexedAt: newest},
		},
	}

	mux := http.NewServeMux()
	(&CodeHandler{
		Content: store,
		Profile: ProfileLocalAuthoritative,
	}).Mount(mux)

	muxWithEmptyGraph := http.NewServeMux()
	(&CodeHandler{
		Neo4j:   emptyGraphQuery946{},
		Content: store,
		Profile: ProfileLocalAuthoritative,
	}).Mount(muxWithEmptyGraph)

	cases := []struct {
		name string
		mux  *http.ServeMux
		body string
	}{
		{"global name search", mux, `{"query":"HandleOrder","limit":10}`},
		{"repo content fallback no-graph with language (SearchCodeCandidates)", mux, `{"query":"HandleOrder","repo_id":"repo-1","language":"go","limit":10}`},
		{"repo content fallback no-graph unfiltered (name+source)", mux, `{"query":"HandleOrder","repo_id":"repo-1","limit":10}`},
		{"repo content fallback after empty graph with language", muxWithEmptyGraph, `{"query":"HandleOrder","repo_id":"repo-1","language":"go","limit":10}`},
		{"repo content fallback after empty graph unfiltered", muxWithEmptyGraph, `{"query":"HandleOrder","repo_id":"repo-1","limit":10}`},
		{"repo content rank_cursor walk", muxWithEmptyGraph, `{"query":"HandleOrder","repo_id":"repo-1","limit":10,"rank_cursor":"start"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodPost, "/api/v0/code/search", bytes.NewBufferString(tc.body))
			req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
			rec := httptest.NewRecorder()
			tc.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d; body = %s", tc.name, rec.Code, rec.Body.String())
			}
			var env map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode: %v", err)
			}
			truth := env["truth"].(map[string]any)
			if truth["basis"] != string(TruthBasisContentIndex) {
				t.Fatalf("%s basis = %v, want %q", tc.name, truth["basis"], TruthBasisContentIndex)
			}
			data := env["data"].(map[string]any)
			if data["source_backend"] == "graph" {
				t.Fatalf("%s source_backend = %v, must not mislabel content rows as graph", tc.name, data["source_backend"])
			}
			fresh := truth["freshness"].(map[string]any)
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
