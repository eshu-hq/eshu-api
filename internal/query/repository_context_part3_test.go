// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetRepositoryContextHandlesEmptyEnrichmentGracefully(t *testing.T) {
	t.Parallel()

	handler := &RepositoryHandler{
		Neo4j: fakeRepoGraphReader{
			runSingleByMatch: map[string]map[string]any{
				"count(DISTINCT f) as file_count": {
					"id":               "repo-empty",
					"name":             "empty-repo",
					"path":             "/repos/empty-repo",
					"local_path":       "/repos/empty-repo",
					"has_remote":       false,
					"file_count":       int64(0),
					"workload_count":   int64(0),
					"platform_count":   int64(0),
					"dependency_count": int64(0),
				},
			},
			runByMatch: map[string][]map[string]any{},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-empty/context", nil)
	req.SetPathValue("repo_id", "repo-empty")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	// All enrichment sections should be empty slices, not nil
	for _, key := range []string{"entry_points", "infrastructure", "languages", "relationships", "consumers"} {
		val, ok := resp[key].([]any)
		if !ok {
			t.Fatalf("resp[%s] type = %T, want []any", key, resp[key])
		}
		if len(val) != 0 {
			t.Fatalf("len(resp[%s]) = %d, want 0", key, len(val))
		}
	}
}
