// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entity

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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

// TestGetServiceContextAmbiguitySortsByRepoThenIDLikeStory pins parity with
// /services/{name}/story: /context 409 candidates sort by (repo_id, id,
// environment), not id alone, and sort before cutting at
// ServiceWorkloadCandidateLimit so both routes list the identical set and
// order even past the cap.
func TestGetServiceContextAmbiguitySortsByRepoThenIDLikeStory(t *testing.T) {
	t.Parallel()

	rows := []map[string]any{
		{"id": "workload:aaa", "name": "api", "kind": "service", "repo_id": "repo-z", "defining": []any{"repo-z"}},
		{"id": "workload:bbb", "name": "api", "kind": "service", "repo_id": "repo-a", "defining": []any{"repo-a"}},
	}
	handler := &Handler{Neo4j: sameNameWorkloadGraph(t, rows)}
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
			Details struct {
				Candidates []struct {
					ServiceID string `json:"service_id"`
					RepoID    string `json:"repo_id"`
				} `json:"candidates"`
				Truncated bool `json:"truncated"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, recorder.Body.String())
	}
	gotIDs := []string{
		envelope.Error.Details.Candidates[0].ServiceID,
		envelope.Error.Details.Candidates[1].ServiceID,
	}
	wantIDs := []string{"workload:bbb", "workload:aaa"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("candidates order = %v, want %v (repo_id then id parity with /story)", gotIDs, wantIDs)
	}
	if envelope.Error.Details.Truncated {
		t.Fatalf("truncated = true, want false for 2 candidates")
	}

	// Past ServiceWorkloadCandidateLimit (10), a candidate with a higher ID
	// but lower repo_id must still sort into index 0 before cutting to 10.
	manyRows := make([]map[string]any, 0, ServiceWorkloadCandidateLimit+2)
	for i := 1; i <= ServiceWorkloadCandidateLimit+1; i++ {
		repoID := fmt.Sprintf("repo-%02d", i+1)
		manyRows = append(manyRows, map[string]any{
			"id":       fmt.Sprintf("workload:a-%02d", i),
			"name":     "api",
			"kind":     "service",
			"repo_id":  repoID,
			"defining": []any{repoID},
		})
	}
	manyRows = append(manyRows, map[string]any{
		"id":       "workload:z-last-by-id",
		"name":     "api",
		"kind":     "service",
		"repo_id":  "repo-00",
		"defining": []any{"repo-00"},
	})
	handlerMany := &Handler{Neo4j: sameNameWorkloadGraph(t, manyRows)}
	muxMany := http.NewServeMux()
	handlerMany.Mount(muxMany)

	reqMany := httptest.NewRequest(http.MethodGet, "/api/v0/services/api/context", nil)
	reqMany.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	recMany := httptest.NewRecorder()
	muxMany.ServeHTTP(recMany, reqMany)

	if got, want := recMany.Code, http.StatusConflict; got != want {
		t.Fatalf("many status = %d, want %d; body = %s", got, want, recMany.Body.String())
	}
	var manyEnv struct {
		Error struct {
			Details struct {
				Candidates []struct {
					ServiceID string `json:"service_id"`
					RepoID    string `json:"repo_id"`
				} `json:"candidates"`
				Truncated bool `json:"truncated"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recMany.Body.Bytes(), &manyEnv); err != nil {
		t.Fatalf("json.Unmarshal(many): %v", err)
	}
	if got, want := len(manyEnv.Error.Details.Candidates), ServiceWorkloadCandidateLimit; got != want {
		t.Fatalf("many candidates len = %d, want %d", got, want)
	}
	if got, want := manyEnv.Error.Details.Candidates[0].ServiceID, "workload:z-last-by-id"; got != want {
		t.Fatalf("many candidates[0].service_id = %q, want %q (sorted before cap)", got, want)
	}
	if !manyEnv.Error.Details.Truncated {
		t.Fatalf("many truncated = false, want true for %d candidates", len(manyRows))
	}
}

// TestGetServiceContextAmbiguousHandleEchoesRawSelector pins parity with
// /services/{name}/story when the caller passes a workload: handle: both routes
// echo the raw handle selector (e.g. "workload:checkout") in details.selector
// and the error message, not the stripped bare name.
func TestGetServiceContextAmbiguousHandleEchoesRawSelector(t *testing.T) {
	t.Parallel()

	rows := []map[string]any{
		{"id": "workload:checkout-1", "name": "checkout", "kind": "service", "repo_id": "repo-a", "defining": []any{"repo-a"}},
		{"id": "workload:checkout-2", "name": "checkout", "kind": "service", "repo_id": "repo-b", "defining": []any{"repo-b"}},
	}
	handler := &Handler{Neo4j: sameNameWorkloadGraph(t, rows)}
	mux := http.NewServeMux()
	handler.Mount(mux)

	for _, target := range []string{
		"/api/v0/services/workload:checkout/context",
		"/api/v0/services/workload:checkout/story",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if got, want := rec.Code, http.StatusConflict; got != want {
			t.Fatalf("%s status = %d, want %d; body = %s", target, got, want, rec.Body.String())
		}
		var env struct {
			Error struct {
				Message string `json:"message"`
				Details struct {
					Selector string `json:"selector"`
				} `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("%s json.Unmarshal: %v; body = %s", target, err, rec.Body.String())
		}
		if got, want := env.Error.Details.Selector, "workload:checkout"; got != want {
			t.Fatalf("%s details.selector = %q, want %q", target, got, want)
		}
		if !strings.Contains(env.Error.Message, "workload:checkout") {
			t.Fatalf("%s error.message = %q, want raw selector %q", target, env.Error.Message, "workload:checkout")
		}
	}
}
