// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func rowAllowedByCypherScope(row map[string]any, cypher string, params map[string]any) bool {
	if !strings.Contains(cypher, "w.repo_id IN $allowed_repository_ids") {
		return true
	}
	allowed, _ := params["allowed_repository_ids"].([]string)
	return slices.Contains(allowed, querycontract.StringVal(row, "repo_id"))
}

// selectorWorkloadGraph answers both the legacy name/id workload-context
// reads and the selector candidate reads (#13596) for same-name workloads,
// honoring $service_id, $service_name, $repo_id, and $allowed_repository_ids
// predicates present in the emitted Cypher.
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
			case strings.Contains(cypher, "MATCH (r:Repository)") && strings.Contains(cypher, "r.id IN $repo_ids"):
				repoIDs, _ := params["repo_ids"].([]string)
				out := make([]map[string]any, 0, len(repoIDs))
				for _, repoID := range repoIDs {
					out = append(out, map[string]any{"repo_id": repoID, "repo_name": repoID})
				}
				return out, nil
			case strings.Contains(cypher, "w.id = $service_id"):
				var out []map[string]any
				for _, row := range rows {
					if querycontract.StringVal(row, "id") != querycontract.StringVal(params, "service_id") {
						continue
					}
					if strings.Contains(cypher, "w.repo_id = $repo_id") && querycontract.StringVal(row, "repo_id") != querycontract.StringVal(params, "repo_id") {
						continue
					}
					if !rowAllowedByCypherScope(row, cypher, params) {
						continue
					}
					out = append(out, row)
				}
				return out, nil
			case strings.Contains(cypher, "w.name = $service_id"):
				var out []map[string]any
				for _, row := range rows {
					if querycontract.StringVal(row, "name") != querycontract.StringVal(params, "service_id") {
						continue
					}
					if strings.Contains(cypher, "w.repo_id = $repo_id") && querycontract.StringVal(row, "repo_id") != querycontract.StringVal(params, "repo_id") {
						continue
					}
					if !rowAllowedByCypherScope(row, cypher, params) {
						continue
					}
					out = append(out, row)
				}
				return out, nil
			case strings.Contains(cypher, "w.repo_id = $repo_id"):
				var out []map[string]any
				for _, row := range rows {
					if querycontract.StringVal(row, "repo_id") != querycontract.StringVal(params, "repo_id") {
						continue
					}
					if strings.Contains(cypher, "w.name = $service_name") && querycontract.StringVal(row, "name") != querycontract.StringVal(params, "service_name") {
						continue
					}
					if !rowAllowedByCypherScope(row, cypher, params) {
						continue
					}
					out = append(out, row)
				}
				return out, nil
			case strings.Contains(cypher, "MATCH (w:Workload)") && strings.Contains(cypher, "w.name = $service_name"):
				var out []map[string]any
				for _, row := range rows {
					if querycontract.StringVal(row, "name") != querycontract.StringVal(params, "service_name") {
						continue
					}
					if !rowAllowedByCypherScope(row, cypher, params) {
						continue
					}
					out = append(out, row)
				}
				return out, nil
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

func serveServiceContextRequest(
	t *testing.T,
	handler *Handler,
	ctx context.Context,
	target string,
	accept string,
) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)
	return recorder
}

// TestGetServiceContextUnknownServiceIDReturnsNotFound exercises the
// selector branch on GET /api/v0/services/api/context when ?service_id
// matches no workload: the route must answer 404 instead of falling back
// to the bare-name lookup.
func TestGetServiceContextUnknownServiceIDReturnsNotFound(t *testing.T) {
	t.Parallel()

	handler := &Handler{Neo4j: selectorWorkloadGraph(t, selectorWorkloadRows())}
	rec := serveServiceContextRequest(
		t,
		handler,
		t.Context(),
		"/api/v0/services/api/context?service_id=workload:missing",
		querycontract.EnvelopeMIMEType,
	)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body = %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if got, want := querycontract.StringVal(payload, "detail"), "service not found"; got != want {
		t.Fatalf("detail = %q, want %q; body = %s", got, want, rec.Body.String())
	}
}

// TestGetServiceContextAmbiguousSameRepoReturnsConflict exercises the
// selector branch on GET /api/v0/services/api/context when ?repo scopes
// to a repository holding two same-name workloads: serviceStoryResolutionError
// must answer 409 ambiguous carrying only that repository's candidates.
func TestGetServiceContextAmbiguousSameRepoReturnsConflict(t *testing.T) {
	t.Parallel()

	rows := []map[string]any{
		{"id": "workload:api-1", "name": "api", "kind": "service", "repo_id": "repository:r_a", "defining": []any{"repository:r_a"}},
		{"id": "workload:api-2", "name": "api", "kind": "service", "repo_id": "repository:r_a", "defining": []any{"repository:r_a"}},
		{"id": "workload:api-3", "name": "api", "kind": "service", "repo_id": "repository:r_b", "defining": []any{"repository:r_b"}},
	}
	handler := &Handler{Neo4j: selectorWorkloadGraph(t, rows)}
	rec := serveServiceContextRequest(
		t,
		handler,
		t.Context(),
		"/api/v0/services/api/context?repo=repository:r_a",
		querycontract.EnvelopeMIMEType,
	)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body = %s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if got, want := envelope.Error.Code, string(querycontract.ErrorCodeAmbiguous); got != want {
		t.Fatalf("error.code = %q, want %q; body = %s", got, want, rec.Body.String())
	}
	if got, want := envelope.Error.Details["status"], "ambiguous"; got != want {
		t.Fatalf("details.status = %v, want %q", got, want)
	}
	candidates, _ := envelope.Error.Details["candidates"].([]any)
	if len(candidates) != 2 {
		t.Fatalf("len(candidates) = %d, want 2; details = %#v", len(candidates), envelope.Error.Details)
	}
	gotIDs := make([]string, 0, len(candidates))
	for _, raw := range candidates {
		item, _ := raw.(map[string]any)
		gotIDs = append(gotIDs, querycontract.StringVal(item, "service_id"))
	}
	if want := []string{"workload:api-1", "workload:api-2"}; !slices.Equal(gotIDs, want) {
		t.Fatalf("candidate service_ids = %v, want %v", gotIDs, want)
	}
}

// TestGetServiceContextScopedGrantExcludesOtherRepo exercises the selector
// branch under a scoped RepositoryAccessFilter allowing only repository:r_a:
// selecting ?service_id=workload:api-2 (in excluded repository:r_b) must
// return 404 while ?service_id=workload:api-1 (in repository:r_a) succeeds,
// and the candidate query must carry the repository scope predicate.
func TestGetServiceContextScopedGrantExcludesOtherRepo(t *testing.T) {
	t.Parallel()

	base := selectorWorkloadGraph(t, selectorWorkloadRows())
	var sawScopePredicate bool
	reader := graph.FakeGraphReader{
		RunSingleFn: base.RunSingleFn,
		RunFn: func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "w.id = $service_id") &&
				strings.Contains(cypher, "w.repo_id IN $allowed_repository_ids") {
				allowed, _ := params["allowed_repository_ids"].([]string)
				if slices.Equal(allowed, []string{"repository:r_a"}) {
					sawScopePredicate = true
				}
			}
			return base.RunFn(ctx, cypher, params)
		},
	}

	scopedCtx := auth.ContextWithAuthContext(t.Context(), auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		TenantID:             "tenant-a",
		WorkspaceID:          "workspace-a",
		AllowedRepositoryIDs: []string{"repository:r_a"},
	})
	handler := &Handler{Neo4j: reader}

	denied := serveServiceContextRequest(
		t,
		handler,
		scopedCtx,
		"/api/v0/services/api/context?service_id=workload:api-2",
		querycontract.EnvelopeMIMEType,
	)
	if denied.Code != http.StatusNotFound {
		t.Fatalf("excluded service_id status = %d, want 404; body = %s", denied.Code, denied.Body.String())
	}
	if !sawScopePredicate {
		t.Fatal("candidate query did not carry w.repo_id IN $allowed_repository_ids with [repository:r_a]")
	}

	excludedRepo := serveServiceContextRequest(
		t,
		handler,
		scopedCtx,
		"/api/v0/services/api/context?repo=repository:r_b",
		querycontract.EnvelopeMIMEType,
	)
	if excludedRepo.Code != http.StatusNotFound {
		t.Fatalf("excluded repo selector status = %d, want 404; body = %s", excludedRepo.Code, excludedRepo.Body.String())
	}

	allowed := serveServiceContextRequest(
		t,
		handler,
		scopedCtx,
		"/api/v0/services/api/context?service_id=workload:api-1",
		"",
	)
	if allowed.Code != http.StatusOK {
		t.Fatalf("granted service_id status = %d, want 200; body = %s", allowed.Code, allowed.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(allowed.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, allowed.Body.String())
	}
	if got, want := querycontract.StringVal(body, "id"), "workload:api-1"; got != want {
		t.Fatalf("id = %q, want %q", got, want)
	}
}
