// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entity

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func twoGrantedSameNameWorkloads() []map[string]any {
	return []map[string]any{
		{"id": "workload:api-1", "name": "api", "kind": "service", "repo_id": "repo-a", "defining": []any{"repo-a"}},
		{"id": "workload:api-2", "name": "api", "kind": "service", "repo_id": "repo-b", "defining": []any{"repo-b"}},
	}
}

// TestGetServiceContextAmbiguousBareNameReturnsConflict pins #930: a bare
// name that matches several granted workloads must answer the same 409
// disambiguation payload as GET /services/{name}/story, not silently serve
// the lowest-id workload (which can be an empty stub with repo_id "").
func TestGetServiceContextAmbiguousBareNameReturnsConflict(t *testing.T) {
	t.Parallel()

	handler := &Handler{Neo4j: sameNameWorkloadGraph(t, twoGrantedSameNameWorkloads())}
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/v0/services/api/context", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	recorder := httptest.NewRecorder()

	mux.ServeHTTP(recorder, req)

	if got, want := recorder.Code, http.StatusConflict; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, recorder.Body.String())
	}
	var envelope struct {
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, recorder.Body.String())
	}
	if got, want := envelope.Error.Code, string(querycontract.ErrorCodeAmbiguous); got != want {
		t.Fatalf("error.code = %q, want %q", got, want)
	}
	if got, want := envelope.Error.Details["status"], "ambiguous"; got != want {
		t.Fatalf("details.status = %v, want %q", got, want)
	}
	candidates, _ := envelope.Error.Details["candidates"].([]any)
	if len(candidates) != 2 {
		t.Fatalf("details.candidates = %v, want 2 disambiguation candidates", envelope.Error.Details["candidates"])
	}
	first, _ := candidates[0].(map[string]any)
	if got, want := first["service_id"], "workload:api-1"; got != want {
		t.Fatalf("candidates[0].service_id = %v, want %q", got, want)
	}
}

// TestGetServiceContextUniqueBareNameStillServes keeps the happy path: a bare
// name matching exactly one granted workload is served, not refused.
func TestGetServiceContextUniqueBareNameStillServes(t *testing.T) {
	t.Parallel()

	handler := &Handler{Neo4j: sameNameWorkloadGraph(t, twoGrantedSameNameWorkloads()[:1])}
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/v0/services/api/context", nil)
	recorder := httptest.NewRecorder()

	mux.ServeHTTP(recorder, req)

	if got, want := recorder.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, recorder.Body.String())
	}
}

// TestGetServiceContextAmbiguityIgnoresUngrantedWorkloads proves the 409 never
// counts workloads the caller's grant refuses: a scoped caller with one
// granted and one ungranted same-name workload gets the granted one.
func TestGetServiceContextAmbiguityIgnoresUngrantedWorkloads(t *testing.T) {
	t.Parallel()

	ctx := auth.ContextWithAuthContext(t.Context(), auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		AllowedRepositoryIDs: []string{"repo-a"},
	})
	handler := &Handler{Neo4j: sameNameWorkloadGraph(t, twoGrantedSameNameWorkloads())}
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/v0/services/api/context", nil).WithContext(ctx)
	recorder := httptest.NewRecorder()

	mux.ServeHTTP(recorder, req)

	if got, want := recorder.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, recorder.Body.String())
	}
}
