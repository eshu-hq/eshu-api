// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
)

func TestIaCResourcesStateResourceScopedRepoIsolationAndDeterminism(t *testing.T) {
	t.Parallel()

	t.Run("state-scope-only token redacts ungranted config_repo_id and MATCHES_STATE repo_id", func(t *testing.T) {
		t.Parallel()

		var matchCypher string
		var matchParams map[string]any
		store := &stubIaCInventoryStore{
			candidates: []InventoryCandidate{
				{ID: "tsr-config-ungranted", Name: "aws_s3_bucket.config", GenerationID: "gen-1"},
				{ID: "tsr-edge-ungranted", Name: "aws_s3_bucket.edge", GenerationID: "gen-1"},
			},
		}
		graph := &routingIaCGraph{runFn: func(cypher string, params map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "MATCHES_STATE") {
				matchCypher = cypher
				matchParams = params
				return []map[string]any{
					{"uid": "tsr-config-ungranted", "repo_id": "repository:repo-B"},
					{"uid": "tsr-edge-ungranted", "repo_id": "repository:repo-B"},
				}, nil
			}
			return []map[string]any{
				{
					"id": "tsr-config-ungranted", "name": "aws_s3_bucket.config", "resource_name": "config",
					"type": "aws_s3_bucket", "provider": "aws", "repo_id": "repository:repo-B",
					"relative_path": "tfstate://s3/prod", "generation_id": "gen-1",
				},
				{
					"id": "tsr-edge-ungranted", "name": "aws_s3_bucket.edge", "resource_name": "edge",
					"type": "aws_s3_bucket", "provider": "aws", "repo_id": "",
					"relative_path": "tfstate://s3/prod", "generation_id": "gen-1",
				},
			}, nil
		}}

		handler := &Handler{Graph: graph, Inventory: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/iac/resources?kind=state-resource&limit=10", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
			Mode:            auth.AuthModeScoped,
			TenantID:        "tenant-a",
			AllowedScopeIDs: []string{"terraform_state:s3/prod"},
		}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if got, want := w.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
		}
		body := decodeIaCResourceList(t, w)
		if len(body.Resources) != 2 {
			t.Fatalf("resources len = %d, want 2: %+v", len(body.Resources), body.Resources)
		}
		for _, res := range body.Resources {
			if res.RepoID != "" {
				t.Fatalf("state-scope-only token leaked ungranted repo_id %q on %s", res.RepoID, res.ID)
			}
		}
		if !strings.Contains(matchCypher, "c.repo_id IN $allowed_repo_ids") {
			t.Fatalf("scoped MATCHES_STATE query must filter c.repo_id IN $allowed_repo_ids: %s", matchCypher)
		}
		if !strings.Contains(matchCypher, "min(c.repo_id)") || !strings.Contains(matchCypher, "ORDER BY uid") {
			t.Fatalf("MATCHES_STATE query must aggregate min(c.repo_id) and ORDER BY uid: %s", matchCypher)
		}
		allowed, _ := matchParams["allowed_repo_ids"].([]string)
		if len(allowed) != 1 || allowed[0] != "terraform_state:s3/prod" {
			t.Fatalf("allowed_repo_ids = %#v, want [terraform_state:s3/prod]", matchParams["allowed_repo_ids"])
		}
	})

	t.Run("scoped token with granted repo-A gets repo-A and redacts ungranted repo-B and repo-0", func(t *testing.T) {
		t.Parallel()

		store := &stubIaCInventoryStore{
			candidates: []InventoryCandidate{
				{ID: "tsr-config-granted", Name: "aws_s3_bucket.a_granted", GenerationID: "gen-1"},
				{ID: "tsr-config-ungranted", Name: "aws_s3_bucket.b_ungranted", GenerationID: "gen-1"},
				{ID: "tsr-edge-mixed", Name: "aws_s3_bucket.c_mixed", GenerationID: "gen-1"},
			},
		}
		graph := &routingIaCGraph{runFn: func(cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "MATCHES_STATE") {
				return []map[string]any{
					{"uid": "tsr-config-ungranted", "repo_id": "repository:repo-B"},
					{"uid": "tsr-edge-mixed", "repo_id": "repository:repo-0"},
					{"uid": "tsr-edge-mixed", "repo_id": "repository:repo-A"},
				}, nil
			}
			return []map[string]any{
				{
					"id": "tsr-config-granted", "name": "aws_s3_bucket.a_granted", "resource_name": "a_granted",
					"type": "aws_s3_bucket", "provider": "aws", "repo_id": "repository:repo-A",
					"relative_path": "tfstate://s3/prod", "generation_id": "gen-1",
				},
				{
					"id": "tsr-config-ungranted", "name": "aws_s3_bucket.b_ungranted", "resource_name": "b_ungranted",
					"type": "aws_s3_bucket", "provider": "aws", "repo_id": "repository:repo-B",
					"relative_path": "tfstate://s3/prod", "generation_id": "gen-1",
				},
				{
					"id": "tsr-edge-mixed", "name": "aws_s3_bucket.c_mixed", "resource_name": "c_mixed",
					"type": "aws_s3_bucket", "provider": "aws", "repo_id": "repository:repo-B",
					"relative_path": "tfstate://s3/prod", "generation_id": "gen-1",
				},
			}, nil
		}}

		handler := &Handler{Graph: graph, Inventory: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/iac/resources?kind=state-resource&limit=10", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
			Mode:                 auth.AuthModeScoped,
			TenantID:             "tenant-a",
			AllowedScopeIDs:      []string{"terraform_state:s3/prod"},
			AllowedRepositoryIDs: []string{"repository:repo-A"},
		}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if got, want := w.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
		}
		body := decodeIaCResourceList(t, w)
		if len(body.Resources) != 3 {
			t.Fatalf("resources len = %d, want 3: %+v", len(body.Resources), body.Resources)
		}
		gotByID := make(map[string]string, len(body.Resources))
		for _, res := range body.Resources {
			gotByID[res.ID] = res.RepoID
		}
		if gotByID["tsr-config-granted"] != "repository:repo-A" {
			t.Fatalf("tsr-config-granted repo_id = %q, want repository:repo-A", gotByID["tsr-config-granted"])
		}
		if gotByID["tsr-config-ungranted"] != "" {
			t.Fatalf("tsr-config-ungranted repo_id = %q, want empty", gotByID["tsr-config-ungranted"])
		}
		if gotByID["tsr-edge-mixed"] != "repository:repo-A" {
			t.Fatalf("tsr-edge-mixed repo_id = %q, want repository:repo-A", gotByID["tsr-edge-mixed"])
		}
	})

	t.Run("multiple incoming MATCHES_STATE edges choose lexicographically smallest repo_id deterministically", func(t *testing.T) {
		t.Parallel()

		var matchCypher string
		store := &stubIaCInventoryStore{
			candidates: []InventoryCandidate{
				{ID: "tsr-1", Name: "aws_s3_bucket.one", GenerationID: "gen-1"},
				{ID: "tsr-2", Name: "aws_s3_bucket.two", GenerationID: "gen-1"},
			},
		}
		graph := &routingIaCGraph{runFn: func(cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "MATCHES_STATE") {
				matchCypher = cypher
				return []map[string]any{
					{"uid": "tsr-1", "repo_id": "repository:repo-z"},
					{"uid": "tsr-1", "repo_id": "repository:repo-a"},
					{"uid": "tsr-2", "repo_id": "repository:repo-m"},
				}, nil
			}
			return []map[string]any{
				{
					"id": "tsr-1", "name": "aws_s3_bucket.one", "resource_name": "one",
					"type": "aws_s3_bucket", "provider": "aws", "repo_id": "",
					"relative_path": "tfstate://s3/prod", "generation_id": "gen-1",
				},
				{
					"id": "tsr-2", "name": "aws_s3_bucket.two", "resource_name": "two",
					"type": "aws_s3_bucket", "provider": "aws", "repo_id": "",
					"relative_path": "tfstate://s3/prod", "generation_id": "gen-1",
				},
			}, nil
		}}

		handler := &Handler{Graph: graph, Inventory: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/iac/resources?kind=state-resource&limit=10", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if got, want := w.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
		}
		body := decodeIaCResourceList(t, w)
		if len(body.Resources) != 2 {
			t.Fatalf("resources len = %d, want 2: %+v", len(body.Resources), body.Resources)
		}
		if body.Resources[0].RepoID != "repository:repo-a" || body.Resources[1].RepoID != "repository:repo-m" {
			t.Fatalf("deterministic repo_ids = [%q, %q], want [repository:repo-a, repository:repo-m]",
				body.Resources[0].RepoID, body.Resources[1].RepoID)
		}
		if !strings.Contains(matchCypher, "min(c.repo_id)") || !strings.Contains(matchCypher, "ORDER BY uid") {
			t.Fatalf("MATCHES_STATE query must aggregate min(c.repo_id) and ORDER BY uid: %s", matchCypher)
		}
	})

	t.Run("scoped token fails closed on ungranted repository filter before Postgres search", func(t *testing.T) {
		t.Parallel()

		store := &stubIaCInventoryStore{
			candidates: []InventoryCandidate{
				{ID: "tsr-1", Name: "aws_s3_bucket.one", GenerationID: "gen-1"},
			},
		}
		graph := &routingIaCGraph{runFn: func(string, map[string]any) ([]map[string]any, error) {
			t.Fatal("graph should not be queried for ungranted repository filter")
			return nil, nil
		}}

		handler := &Handler{Graph: graph, Inventory: store}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/iac/resources?kind=state-resource&repository=repository:repo-B&limit=10", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
			Mode:            auth.AuthModeScoped,
			TenantID:        "tenant-a",
			AllowedScopeIDs: []string{"terraform_state:s3/prod"},
		}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if got, want := w.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
		}
		body := decodeIaCResourceList(t, w)
		if len(body.Resources) != 0 {
			t.Fatalf("ungranted repository filter returned %d resources, want 0", len(body.Resources))
		}
	})
}

func TestIaCResourcesStateResourceRepoFallbackHitsBatchCapMarksTruncatedWithCursor(t *testing.T) {
	t.Parallel()

	const (
		batchSize  = resourcesMaxLimit + 1
		capRows    = maxStateResourceRepoFallbackBatches * batchSize // 25 * 201 = 5025
		totalRows  = capRows + 3
		targetRepo = "repository:infra-prod"
		otherRepo  = "repository:other-repo"
		earlyMatch = 5
		lateMatch  = capRows + 1 // sits in batch 26
	)

	makeFixtures := func(includeEarlyMatch bool) (*filteringStateInventoryStore, *routingIaCGraph, InventoryCandidate) {
		all := make([]InventoryCandidate, totalRows)
		repoByID := make(map[string]string, totalRows)
		for i := range totalRows {
			id := fmt.Sprintf("tsr-%05d", i)
			name := fmt.Sprintf("aws_s3_bucket.res_%05d", i)
			all[i] = InventoryCandidate{ID: id, Name: name, GenerationID: "gen-1"}
			switch {
			case includeEarlyMatch && i == earlyMatch:
				repoByID[id] = targetRepo
			case i == lateMatch:
				repoByID[id] = targetRepo
			default:
				repoByID[id] = otherRepo
			}
		}
		store := &filteringStateInventoryStore{all: all}
		graph := &routingIaCGraph{runFn: func(cypher string, params map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "MATCHES_STATE") {
				return nil, nil
			}
			ids, _ := params["candidate_ids"].([]string)
			rows := make([]map[string]any, 0, len(ids))
			for _, id := range ids {
				var idx int
				if _, err := fmt.Sscanf(id, "tsr-%05d", &idx); err != nil {
					return nil, err
				}
				c := all[idx]
				rows = append(rows, map[string]any{
					"id":            c.ID,
					"name":          c.Name,
					"resource_name": fmt.Sprintf("res_%05d", idx),
					"type":          "aws_s3_bucket",
					"provider":      "aws",
					"repo_id":       repoByID[c.ID],
					"relative_path": "tfstate://s3/prod",
					"generation_id": c.GenerationID,
				})
			}
			return rows, nil
		}}
		return store, graph, all[capRows-1]
	}

	for _, tc := range []struct {
		name              string
		includeEarlyMatch bool
		wantPage1Count    int
	}{
		{
			name:              "zero matches in first 25 batches still returns truncated=true and advances past 25th batch",
			includeEarlyMatch: false,
			wantPage1Count:    0,
		},
		{
			name:              "partial matches in first 25 batches return truncated=true and cursor advances past 25th batch",
			includeEarlyMatch: true,
			wantPage1Count:    1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, graph, batch25Last := makeFixtures(tc.includeEarlyMatch)
			handler := &Handler{Graph: graph, Inventory: store}
			mux := http.NewServeMux()
			handler.Mount(mux)

			// Page 1: hits the 25-batch fallback scan cap before reaching lateMatch in batch 26.
			req1 := httptest.NewRequest(http.MethodGet, "/api/v0/iac/resources?kind=state-resource&repository="+url.QueryEscape(targetRepo)+"&limit=10", nil)
			w1 := httptest.NewRecorder()
			mux.ServeHTTP(w1, req1)
			if got, want := w1.Code, http.StatusOK; got != want {
				t.Fatalf("page1 status = %d, want %d; body = %s", got, want, w1.Body.String())
			}
			body1 := decodeIaCResourceList(t, w1)
			if body1.Count != tc.wantPage1Count || len(body1.Resources) != tc.wantPage1Count {
				t.Fatalf("page1 count/resources = %d/%d, want %d", body1.Count, len(body1.Resources), tc.wantPage1Count)
			}
			if !body1.Truncated {
				t.Fatalf("page1 truncated = false, want true when >%d state-resources hit 25-batch fallback cap", capRows)
			}
			afterName, _ := body1.NextCursor["after_name"].(string)
			afterID, _ := body1.NextCursor["after_id"].(string)
			if afterName != batch25Last.Name || afterID != batch25Last.ID {
				t.Fatalf("page1 next_cursor = %v, want after_name=%q after_id=%q", body1.NextCursor, batch25Last.Name, batch25Last.ID)
			}

			// Page 2: following next_cursor advances cleanly into batch 26 and returns lateMatch with truncated=false.
			page2URL := fmt.Sprintf(
				"/api/v0/iac/resources?kind=state-resource&repository=%s&limit=10&after_name=%s&after_id=%s",
				url.QueryEscape(targetRepo),
				url.QueryEscape(afterName),
				url.QueryEscape(afterID),
			)
			req2 := httptest.NewRequest(http.MethodGet, page2URL, nil)
			w2 := httptest.NewRecorder()
			mux.ServeHTTP(w2, req2)
			if got, want := w2.Code, http.StatusOK; got != want {
				t.Fatalf("page2 status = %d, want %d; body = %s", got, want, w2.Body.String())
			}
			body2 := decodeIaCResourceList(t, w2)
			if body2.Truncated {
				t.Fatalf("page2 truncated = true, want false after exhausting remaining batch-26 rows")
			}
			if len(body2.Resources) != 1 || body2.Resources[0].ID != fmt.Sprintf("tsr-%05d", lateMatch) {
				t.Fatalf("page2 resources = %+v, want [tsr-%05d]", body2.Resources, lateMatch)
			}
		})
	}
}
