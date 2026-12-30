// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// selectorWorkloadGraph answers both the legacy name/id workload-context
// reads and the selector candidate reads (#13596) for two same-name
// workloads in different repositories.
func selectorWorkloadGraph(t *testing.T, rows []map[string]any) graph.FakeGraphReader {
	t.Helper()
	byID := func(id string) map[string]any {
		for _, row := range rows {
			if querycontract.StringVal(row, "id") == id {
				return row
			}
		}
		return nil
	}
	return graph.FakeGraphReader{
		RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
			switch {
			case strings.Contains(cypher, "w.id = $workload_id"):
				return byID(querycontract.StringVal(params, "workload_id")), nil
			case strings.Contains(cypher, "w.id = $service_name"):
				return byID(querycontract.StringVal(params, "service_name")), nil
			case strings.Contains(cypher, "w.name = $service_name"):
				if len(rows) == 0 {
					return nil, nil
				}
				return rows[0], nil
			default:
				return nil, nil
			}
		},
		RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			graph.AssertCypherHasNoBrokenAndOr(t, cypher)
			switch {
			case strings.Contains(cypher, "MATCH (w:Workload {id: $workload_id})<-[:DEFINES]-(r:Repository)"):
				if row := byID(querycontract.StringVal(params, "workload_id")); row != nil {
					repoID := querycontract.StringVal(row, "repo_id")
					return []map[string]any{{"repo_id": repoID, "repo_name": repoID}}, nil
				}
				return nil, nil
			case strings.Contains(cypher, "$service_id"):
				var out []map[string]any
				for _, row := range rows {
					if querycontract.StringVal(row, "id") == querycontract.StringVal(params, "service_id") {
						out = append(out, row)
					}
				}
				return out, nil
			case strings.Contains(cypher, "w.repo_id = $repo_id"):
				var out []map[string]any
				for _, row := range rows {
					if querycontract.StringVal(row, "repo_id") == querycontract.StringVal(params, "repo_id") {
						out = append(out, row)
					}
				}
				return out, nil
			case strings.Contains(cypher, "MATCH (w:Workload)") && strings.Contains(cypher, "w.name = $service_name"):
				return rows, nil
			default:
				return nil, nil
			}
		},
	}
}

func selectorWorkloadRows() []map[string]any {
	return []map[string]any{
		{"id": "workload:api-1", "name": "api", "kind": "service", "repo_id": "repository:r_a", "defining": []any{"repository:r_a"}},
		{"id": "workload:api-2", "name": "api", "kind": "service", "repo_id": "repository:r_b", "defining": []any{"repository:r_b"}},
	}
}

func getServiceContextBody(t *testing.T, handler *Handler, target string) (int, map[string]any, string) {
	t.Helper()
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, target, nil)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)
	var body map[string]any
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("json.Unmarshal: %v; body = %s", err, recorder.Body.String())
		}
	}
	return recorder.Code, body, recorder.Body.String()
}

// TestGetServiceContextHonorsServiceIDQueryParam pins #13596 item 1: the
// 409 advice ("pass the service_id of one candidate") must work on
// /services/{name}/context, not only on /story.
func TestGetServiceContextHonorsServiceIDQueryParam(t *testing.T) {
	t.Parallel()

	handler := &Handler{Neo4j: selectorWorkloadGraph(t, selectorWorkloadRows())}
	status, body, raw := getServiceContextBody(t, handler, "/api/v0/services/api/context?service_id=workload:api-2")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", status, raw)
	}
	if got, want := querycontract.StringVal(body, "id"), "workload:api-2"; got != want {
		t.Fatalf("id = %q, want %q", got, want)
	}
	if got, want := querycontract.StringVal(body, "repo_id"), "repository:r_b"; got != want {
		t.Fatalf("repo_id = %q, want %q", got, want)
	}
}

// TestGetServiceContextHonorsRepoQueryParam pins #13596 item 1: ?repo
// separates same-named services in different repositories.
func TestGetServiceContextHonorsRepoQueryParam(t *testing.T) {
	t.Parallel()

	handler := &Handler{Neo4j: selectorWorkloadGraph(t, selectorWorkloadRows())}
	status, body, raw := getServiceContextBody(t, handler, "/api/v0/services/api/context?repo=repository:r_b")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", status, raw)
	}
	if got, want := querycontract.StringVal(body, "id"), "workload:api-2"; got != want {
		t.Fatalf("id = %q, want %q", got, want)
	}
}

// TestGetServiceContextStripsInternalScratchKeys pins #13596 item 1: the
// story-build cache key cached into the workload context map during
// enrichment must never serialize on the context route.
func TestGetServiceContextStripsInternalScratchKeys(t *testing.T) {
	t.Parallel()

	// Content is wired so enrichment runs past its content-nil early
	// return to the overview assembly that caches the normalized API
	// surface into the workload context map.
	handler := &Handler{Neo4j: selectorWorkloadGraph(t, selectorWorkloadRows()[:1]), Content: content.FakePortContentStore{}}
	status, body, raw := getServiceContextBody(t, handler, "/api/v0/services/api/context")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", status, raw)
	}
	for key := range body {
		if strings.HasPrefix(key, "__") {
			t.Fatalf("response leaks internal scratch key %q; body = %s", key, raw)
		}
	}
	if strings.Contains(raw, "__service_story_normalized_api_surface") {
		t.Fatalf("response leaks normalized api surface cache; body = %s", raw)
	}
}

// TestGetWorkloadContextStripsInternalScratchKeys pins the same leak on
// /workloads/{id}/context.
func TestGetWorkloadContextStripsInternalScratchKeys(t *testing.T) {
	t.Parallel()

	handler := &Handler{
		Content: content.FakePortContentStore{},
		Neo4j: graph.FakeWorkloadGraphReader{
			RunSingleByMatch: map[string]map[string]any{
				"MATCH (w:Workload)": {
					"id": "workload-1", "name": "order-service", "kind": "Deployment",
					"repo_id": "repo-1", "repo_name": "order-service",
					"instances": []any{},
				},
			},
			RunByMatch: map[string][]map[string]any{
				"MATCH (w:Workload {id: $workload_id})<-[:DEFINES]-(r:Repository)": {
					{"repo_id": "repo-1", "repo_name": "order-service"},
				},
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/v0/workloads/workload-1/context", nil)
	req.SetPathValue("workload_id", "workload-1")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", recorder.Code, recorder.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	for key := range body {
		if strings.HasPrefix(key, "__") {
			t.Fatalf("response leaks internal scratch key %q; body = %s", key, recorder.Body.String())
		}
	}
}
