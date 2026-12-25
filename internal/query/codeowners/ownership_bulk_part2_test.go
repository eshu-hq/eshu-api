// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeowners

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestCodeownersOwnershipBulkEdgeOverflowTrimsToCompleteRepos(t *testing.T) {
	t.Parallel()

	// Build codeownersBulkMaxEdgeLimit+1 (10001) edge rows: 5000 for r_a, 5001 for r_b.
	// r_c is on the requested page too, with its edges pushed past the cap.
	// Only r_a is complete; r_b is partial and r_c must NOT be emitted with has_codeowners=false.
	edgeRows := make([]map[string]any, 0, codeownersBulkMaxEdgeLimit+1)
	edgeRows = append(edgeRows, map[string]any{
		"repository_id":   "repository:r_a",
		"repository_name": "alpha",
		"pattern":         "*",
		"source_path":     ".github/CODEOWNERS",
		"order_index":     int64(0),
		"owner_ref":       "@acme/alpha",
	})
	for i := 1; i < 5000; i++ {
		edgeRows = append(edgeRows, map[string]any{
			"repository_id":   "repository:r_a",
			"repository_name": "alpha",
			"pattern":         fmt.Sprintf("/a/%04d/", i),
			"source_path":     ".github/CODEOWNERS",
			"order_index":     int64(i),
			"owner_ref":       "@acme/alpha-sub",
		})
	}
	for i := 0; i < codeownersBulkMaxEdgeLimit+1-5000; i++ {
		edgeRows = append(edgeRows, map[string]any{
			"repository_id":   "repository:r_b",
			"repository_name": "beta",
			"pattern":         fmt.Sprintf("/b/%04d/", i),
			"source_path":     ".github/CODEOWNERS",
			"order_index":     int64(i),
			"owner_ref":       "@acme/beta-sub",
		})
	}

	graph := &recordingCodeownersGraphReader{
		runRowsByCall: [][]map[string]any{
			{
				{"repository_id": "repository:r_a", "repository_name": "alpha", "edge_count": int64(5000)},
				{"repository_id": "repository:r_b", "repository_name": "beta", "edge_count": int64(6000)},
				{"repository_id": "repository:r_c", "repository_name": "gamma", "edge_count": int64(10)},
			},
			edgeRows,
		},
	}
	mux := newCodeownersOwnershipMux(graph, &fakeCodeownersCorrelationStore{})

	req := httptest.NewRequest(http.MethodGet, "/api/v0/codeowners/ownership?limit=10", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}

	var resp struct {
		Repositories []RepositoryOwnershipSummary `json:"repositories"`
		Count        int                          `json:"count"`
		Truncated    bool                         `json:"truncated"`
		NextCursor   struct {
			AfterRepositoryID string `json:"after_repository_id"`
		} `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !resp.Truncated {
		t.Fatal("truncated = false, want true when edge cap overflows")
	}
	if got, want := resp.Count, 1; got != want {
		t.Fatalf("count = %d, want %d (only complete repo r_a; never emit partial r_b or false-empty r_c)", got, want)
	}
	if got, want := resp.Repositories[0].RepositoryID, "repository:r_a"; got != want {
		t.Fatalf("repositories[0].repository_id = %q, want %q", got, want)
	}
	if got, want := resp.Repositories[0].RuleCount, 5000; got != want {
		t.Fatalf("repositories[0].rule_count = %d, want %d", got, want)
	}
	if got, want := resp.NextCursor.AfterRepositoryID, "repository:r_a"; got != want {
		t.Fatalf("next_cursor.after_repository_id = %q, want %q", got, want)
	}
}

func TestCodeownersOwnershipBulkFirstRepoEdgeOverflowResolvesExactDefaultOwners(t *testing.T) {
	t.Parallel()

	// Very first repo r_huge alone exceeds codeownersBulkMaxEdgeLimit (10001 rows).
	// The first 10000 edges contain only path overrides, while the catch-all rule
	// sits past the edge cap and is returned accurately by LastMatchOwnerCypher.
	edgeRows := make([]map[string]any, 0, codeownersBulkMaxEdgeLimit+1)
	for i := 0; i < codeownersBulkMaxEdgeLimit+1; i++ {
		edgeRows = append(edgeRows, map[string]any{
			"repository_id":   "repository:r_huge",
			"repository_name": "huge",
			"pattern":         fmt.Sprintf("/dir/%05d/", i),
			"source_path":     ".github/CODEOWNERS",
			"order_index":     int64(i),
			"owner_ref":       "@acme/path-team",
		})
	}

	graph := &recordingCodeownersGraphReader{
		runRowsByCall: [][]map[string]any{
			{
				{"repository_id": "repository:r_huge", "repository_name": "huge", "edge_count": int64(12000)},
				{"repository_id": "repository:r_next", "repository_name": "next", "edge_count": int64(2)},
			},
			edgeRows,
		},
		singleRow: map[string]any{
			"is_catch_all": int64(1),
			"order_index":  int64(11999),
			"pattern":      "*",
			"owner_refs":   []any{"@acme/catchall-b", "@acme/catchall-a"},
		},
	}
	mux := newCodeownersOwnershipMux(graph, &fakeCodeownersCorrelationStore{})

	req := httptest.NewRequest(http.MethodGet, "/api/v0/codeowners/ownership?limit=10", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}

	var resp struct {
		Repositories []RepositoryOwnershipSummary `json:"repositories"`
		Count        int                          `json:"count"`
		Truncated    bool                         `json:"truncated"`
		NextCursor   struct {
			AfterRepositoryID string `json:"after_repository_id"`
		} `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !resp.Truncated {
		t.Fatal("truncated = false, want true when first repo overflows edge cap")
	}
	if got, want := resp.Count, 1; got != want {
		t.Fatalf("count = %d, want %d (must not emit r_next with false has_codeowners=false)", got, want)
	}
	if got, want := resp.Repositories[0].RepositoryID, "repository:r_huge"; got != want {
		t.Fatalf("repositories[0].repository_id = %q, want %q", got, want)
	}
	if want := []string{"@acme/catchall-a", "@acme/catchall-b"}; !reflect.DeepEqual(resp.Repositories[0].DefaultOwners, want) {
		t.Fatalf("default_owners = %#v, want %#v (resolved via LastMatchOwnerCypher)", resp.Repositories[0].DefaultOwners, want)
	}
	if got, want := graph.lastSingleArgs["repo_id"], "repository:r_huge"; got != want {
		t.Fatalf("LastMatchOwnerCypher repo_id = %#v, want %#v", got, want)
	}
	if got, want := resp.NextCursor.AfterRepositoryID, "repository:r_huge"; got != want {
		t.Fatalf("next_cursor.after_repository_id = %q, want %q", got, want)
	}
}

func TestCodeownersOwnershipBulkRepositoryIDsBatchesGraphSelectorLookup(t *testing.T) {
	t.Parallel()

	t.Run("multi-slug request uses at most 1 batched graph selector lookup and enforces scoped grants", func(t *testing.T) {
		t.Parallel()
		graph := &recordingCodeownersGraphReader{
			runRowsByCall: [][]map[string]any{
				// Call 0: single batched selector lookup returning granted + cross-tenant row
				// (handler must bind allowed_repository_ids AND drop cross-tenant rows).
				{
					{"id": "repository:r_1", "name": "svc-1", "repo_slug": "acme/svc-1"},
					{"id": "repository:r_2", "name": "svc-2", "repo_slug": "acme/svc-2"},
					{"id": "repository:r_secret", "name": "secret", "repo_slug": "other/secret"},
				},
				// Call 1: bulk edge hydration for resolved granted repos.
				{
					{"repository_id": "repository:r_1", "repository_name": "svc-1", "pattern": "*", "source_path": ".github/CODEOWNERS", "order_index": int64(0), "owner_ref": "@acme/team-1"},
					{"repository_id": "repository:r_3", "repository_name": "svc-3", "pattern": "*", "source_path": ".github/CODEOWNERS", "order_index": int64(0), "owner_ref": "@acme/team-3"},
				},
			},
		}
		handler := &Handler{
			Neo4j:        graph,
			Correlations: &fakeCodeownersCorrelationStore{},
		}
		mux := http.NewServeMux()
		handler.Mount(mux)

		// 4 non-canonical selectors + 2 canonical IDs (1 granted, 1 ungranted).
		req := httptest.NewRequest(
			http.MethodGet,
			"/api/v0/codeowners/ownership?repository_ids=acme/svc-1,svc-2,other/secret,unknown/repo,repository:r_3,repository:r_ungranted",
			nil,
		)
		scoped := codeownersScopedTestAuthContext("tenant-acme", []string{"repository:r_1", "repository:r_2", "repository:r_3"})
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), scoped))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if got, want := w.Code, http.StatusOK; got != want {
			t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
		}
		// Exactly 2 graph calls total: 1 batched selector lookup + 1 bulk edge hydration.
		if got, want := len(graph.runCyphers), 2; got != want {
			t.Fatalf("graph Run call count = %d, want %d (1 batched selector + 1 edge hydration)", got, want)
		}
		if !querycontract.GraphParamContains(graph.runParams[0], "allowed_repository_ids", "repository:r_1") {
			t.Fatalf("batched selector lookup missing allowed_repository_ids: %#v", graph.runParams[0])
		}
		if !strings.Contains(graph.runCyphers[0], "$selectors") {
			t.Fatalf("batched selector lookup missing $selectors param: %q", graph.runCyphers[0])
		}

		var resp struct {
			Repositories []RepositoryOwnershipSummary `json:"repositories"`
			Count        int                          `json:"count"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		if got, want := resp.Count, 3; got != want {
			t.Fatalf("count = %d, want %d; body = %s", got, want, w.Body.String())
		}
		gotIDs := []string{resp.Repositories[0].RepositoryID, resp.Repositories[1].RepositoryID, resp.Repositories[2].RepositoryID}
		wantIDs := []string{"repository:r_1", "repository:r_2", "repository:r_3"}
		if !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Fatalf("resolved repo IDs = %#v, want %#v", gotIDs, wantIDs)
		}
	})

	t.Run("batched graph selector lookup detects ambiguity and returns 409", func(t *testing.T) {
		t.Parallel()
		graph := &recordingCodeownersGraphReader{
			runRowsByCall: [][]map[string]any{
				{
					{"id": "repository:r_dup1", "name": "shared", "repo_slug": "org1/shared"},
					{"id": "repository:r_dup2", "name": "shared", "repo_slug": "org2/shared"},
				},
			},
		}
		mux := newCodeownersOwnershipMux(graph, &fakeCodeownersCorrelationStore{})

		req := httptest.NewRequest(http.MethodGet, "/api/v0/codeowners/ownership?repository_ids=shared", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if got, want := w.Code, http.StatusConflict; got != want {
			t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
		}
		if got, want := len(graph.runCyphers), 1; got != want {
			t.Fatalf("graph Run call count = %d, want %d", got, want)
		}
	})
}
