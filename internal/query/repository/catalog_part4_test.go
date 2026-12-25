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

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/repository"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestListCatalogIdentitySortMatchesGoByteOrder(t *testing.T) {
	t.Parallel()

	reader := graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
			return nil, nil
		},
	}
	store := pagedIdentityContentStore{
		FakePortContentStore: content.FakePortContentStore{
			WorkloadIdentities: []repository.CatalogWorkloadIdentityEntry{
				{Name: "api", RepoID: "repository:r2", RepoName: "a"},
				{Name: "workload:api", RepoID: "repository:r1", RepoName: "b"},
			},
		},
	}
	handler := &Handler{Neo4j: reader, Content: store, Profile: querycontract.ProfileLocalAuthoritative}

	rec1 := httptest.NewRecorder()
	handler.listCatalog(rec1, httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=1&offset=0", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("page1 status = %d, want 200; body = %s", rec1.Code, rec1.Body.String())
	}
	var page1 map[string]any
	if err := json.Unmarshal(rec1.Body.Bytes(), &page1); err != nil {
		t.Fatalf("unmarshal page1: %v", err)
	}
	w1 := page1["workloads"].([]any)
	if len(w1) != 1 || w1[0].(map[string]any)["repo_id"] != "repository:r1" {
		t.Fatalf("page1 workloads = %#v, want single row for repository:r1", w1)
	}
	if page1["workloads_truncated"] != true {
		t.Fatalf("page1 workloads_truncated = %#v, want true", page1["workloads_truncated"])
	}

	rec2 := httptest.NewRecorder()
	handler.listCatalog(rec2, httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=1&offset=1", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("page2 status = %d, want 200; body = %s", rec2.Code, rec2.Body.String())
	}
	var page2 map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &page2); err != nil {
		t.Fatalf("unmarshal page2: %v", err)
	}
	w2 := page2["workloads"].([]any)
	if len(w2) != 1 || w2[0].(map[string]any)["repo_id"] != "repository:r2" {
		t.Fatalf("page2 workloads = %#v, want single row for repository:r2", w2)
	}
	if page2["workloads_truncated"] != false {
		t.Fatalf("page2 workloads_truncated = %#v, want false", page2["workloads_truncated"])
	}
}

func TestListCatalogGhostChunkCapPreservesTruncated(t *testing.T) {
	t.Parallel()

	ghosts := make([]map[string]any, 0, 12)
	for i := 0; i < 12; i++ {
		ghosts = append(ghosts, map[string]any{
			"id":   "workload:ghost-" + string(rune('a'+i)),
			"name": "ghost-" + string(rune('a'+i)),
			"kind": "service",
		})
	}
	reader := graph.FakeRepoGraphReader{
		RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "MATCH (w:Workload)") {
				return sliceFakeGraphRows(ghosts, params), nil
			}
			return nil, nil
		},
	}
	handler := &Handler{Neo4j: reader, Profile: querycontract.ProfileLocalAuthoritative}

	rec := httptest.NewRecorder()
	handler.listCatalog(rec, httptest.NewRequest(http.MethodGet, "/api/v0/catalog?limit=1&offset=0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	assertCatalogCollectionLength(t, body, "workloads", 0)
	if body["workloads_truncated"] != true || body["truncated"] != true {
		t.Fatalf("workloads_truncated=%#v truncated=%#v, want true/true after >4 chunks of ghost rows", body["workloads_truncated"], body["truncated"])
	}
}
