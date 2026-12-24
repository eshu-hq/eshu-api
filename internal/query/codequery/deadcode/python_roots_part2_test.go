// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/codequery/deadcode"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestHandleDeadCodeExcludesPythonDataclassAndPropertyRootsFromMetadata(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Profile: querycontract.ProfileLocalAuthoritative,
		Neo4j: graph.FakeGraphReader{
			RunFn: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
				return []map[string]any{
					{
						"entity_id": "python-dataclass", "name": "S3Event", "labels": []any{"Class"},
						"file_path": "models.py", "repo_id": "repo-1", "repo_name": "events", "language": "python",
					},
					{
						"entity_id": "python-post-init", "name": "__post_init__", "labels": []any{"Function"},
						"file_path": "models.py", "repo_id": "repo-1", "repo_name": "events", "language": "python",
					},
					{
						"entity_id": "python-property", "name": "object_url", "labels": []any{"Function"},
						"file_path": "models.py", "repo_id": "repo-1", "repo_name": "events", "language": "python",
					},
					{
						"entity_id": "python-helper", "name": "helper", "labels": []any{"Function"},
						"file_path": "models.py", "repo_id": "repo-1", "repo_name": "events", "language": "python",
					},
				}, nil
			},
		},
		Content: fakeDeadCodeContentStore{
			entities: map[string]deadcode.EntityContent{
				"python-dataclass": {
					EntityID:     "python-dataclass",
					RelativePath: "models.py",
					EntityType:   "Class",
					EntityName:   "S3Event",
					Language:     "python",
					Metadata: map[string]any{
						"dead_code_root_kinds": []string{"python.dataclass_model"},
					},
				},
				"python-post-init": {
					EntityID:     "python-post-init",
					RelativePath: "models.py",
					EntityType:   "Function",
					EntityName:   "__post_init__",
					Language:     "python",
					Metadata: map[string]any{
						"dead_code_root_kinds": []string{"python.dataclass_post_init"},
					},
				},
				"python-property": {
					EntityID:     "python-property",
					RelativePath: "models.py",
					EntityType:   "Function",
					EntityName:   "object_url",
					Language:     "python",
					Metadata: map[string]any{
						"dead_code_root_kinds": []string{"python.property_decorator"},
					},
				},
				"python-helper": {
					EntityID:     "python-helper",
					RelativePath: "models.py",
					EntityType:   "Function",
					EntityName:   "helper",
					Language:     "python",
				},
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/dead-code",
		bytes.NewBufferString(`{"repo_id":"repo-1"}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	results, ok := resp["results"].([]any)
	if !ok {
		t.Fatalf("results type = %T, want []any", resp["results"])
	}
	if got, want := len(results), 1; got != want {
		t.Fatalf("len(results) = %d, want %d", got, want)
	}
	only, ok := results[0].(map[string]any)
	if !ok {
		t.Fatalf("results[0] type = %T, want map[string]any", results[0])
	}
	if got, want := only["entity_id"], "python-helper"; got != want {
		t.Fatalf("results[0][entity_id] = %#v, want %#v", got, want)
	}
}
