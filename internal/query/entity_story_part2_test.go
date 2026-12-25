// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestGetEntityContextUsesGraphPythonTypeAnnotationWithoutContent(t *testing.T) {
	t.Parallel()

	handler := &EntityHandler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if got, want := params["entity_id"], "type-ann-1"; got != want {
					t.Fatalf("params[entity_id] = %#v, want %#v", got, want)
				}
				if want := "e.annotation_kind as annotation_kind"; !strings.Contains(cypher, want) {
					t.Fatalf("cypher = %q, want %q", cypher, want)
				}
				return map[string]any{
					"id":              "type-ann-1",
					"labels":          []any{"TypeAnnotation"},
					"name":            "name",
					"file_path":       "src/app.py",
					"language":        "python",
					"start_line":      int64(10),
					"end_line":        int64(10),
					"repo_id":         "repo-1",
					"repo_name":       "repo-1",
					"annotation_kind": "parameter",
					"context":         "greet",
					"type":            "str",
					"relationships":   []any{},
				}, nil
			},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/type-ann-1/context", nil)
	req.SetPathValue("entity_id", "type-ann-1")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	if got, want := resp["semantic_summary"], "TypeAnnotation name is a parameter annotation for greet with type str."; got != want {
		t.Fatalf("resp[semantic_summary] = %#v, want %#v", got, want)
	}
	if got, want := resp["story"], "TypeAnnotation name is a parameter annotation for greet with type str. Defined in src/app.py (python)."; got != want {
		t.Fatalf("resp[story] = %#v, want %#v", got, want)
	}
	profile, ok := resp["semantic_profile"].(map[string]any)
	if !ok {
		t.Fatalf("resp[semantic_profile] type = %T, want map[string]any", resp["semantic_profile"])
	}
	if got, want := profile["surface_kind"], "parameter_type_annotation"; got != want {
		t.Fatalf("semantic_profile[surface_kind] = %#v, want %#v", got, want)
	}
	if got, want := profile["annotation_kind"], "parameter"; got != want {
		t.Fatalf("semantic_profile[annotation_kind] = %#v, want %#v", got, want)
	}
}

func TestGetEntityContextUsesGraphPythonClassDocstringWithoutContent(t *testing.T) {
	t.Parallel()

	handler := &EntityHandler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if got, want := params["entity_id"], "class-docstring-1"; got != want {
					t.Fatalf("params[entity_id] = %#v, want %#v", got, want)
				}
				if want := "e.docstring as docstring"; !strings.Contains(cypher, want) {
					t.Fatalf("cypher = %q, want %q", cypher, want)
				}
				return map[string]any{
					"id":            "class-docstring-1",
					"labels":        []any{"Class"},
					"name":          "Logged",
					"file_path":     "src/models.py",
					"language":      "python",
					"start_line":    int64(4),
					"end_line":      int64(8),
					"repo_id":       "repo-1",
					"repo_name":     "repo-1",
					"docstring":     "Represents a configured logger.",
					"relationships": []any{},
				}, nil
			},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/class-docstring-1/context", nil)
	req.SetPathValue("entity_id", "class-docstring-1")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	if got, want := resp["semantic_summary"], "Class Logged is documented as \"Represents a configured logger.\"."; got != want {
		t.Fatalf("resp[semantic_summary] = %#v, want %#v", got, want)
	}
	if got, want := resp["story"], "Class Logged is documented as \"Represents a configured logger.\". Defined in src/models.py (python)."; got != want {
		t.Fatalf("resp[story] = %#v, want %#v", got, want)
	}
	profile, ok := resp["semantic_profile"].(map[string]any)
	if !ok {
		t.Fatalf("resp[semantic_profile] type = %T, want map[string]any", resp["semantic_profile"])
	}
	if got, want := profile["surface_kind"], "documented_class"; got != want {
		t.Fatalf("semantic_profile[surface_kind] = %#v, want %#v", got, want)
	}
	if got, want := profile["docstring"], "Represents a configured logger."; got != want {
		t.Fatalf("semantic_profile[docstring] = %#v, want %#v", got, want)
	}
}

func TestGetEntityContextUsesGraphPythonModuleDocstringWithoutContent(t *testing.T) {
	t.Parallel()

	handler := &EntityHandler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if got, want := params["entity_id"], "module-docstring-1"; got != want {
					t.Fatalf("params[entity_id] = %#v, want %#v", got, want)
				}
				if want := "e.docstring as docstring"; !strings.Contains(cypher, want) {
					t.Fatalf("cypher = %q, want %q", cypher, want)
				}
				return map[string]any{
					"id":            "module-docstring-1",
					"labels":        []any{"Module"},
					"name":          "module_docstring",
					"file_path":     "src/module_docstring.py",
					"language":      "python",
					"start_line":    int64(1),
					"end_line":      int64(1),
					"repo_id":       "repo-1",
					"repo_name":     "repo-1",
					"docstring":     "Utilities for payments.",
					"relationships": []any{},
				}, nil
			},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/module-docstring-1/context", nil)
	req.SetPathValue("entity_id", "module-docstring-1")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	if got, want := resp["semantic_summary"], "Module module_docstring is documented as \"Utilities for payments.\"."; got != want {
		t.Fatalf("resp[semantic_summary] = %#v, want %#v", got, want)
	}
	if got, want := resp["story"], "Module module_docstring is documented as \"Utilities for payments.\". Defined in src/module_docstring.py (python)."; got != want {
		t.Fatalf("resp[story] = %#v, want %#v", got, want)
	}
	profile, ok := resp["semantic_profile"].(map[string]any)
	if !ok {
		t.Fatalf("resp[semantic_profile] type = %T, want map[string]any", resp["semantic_profile"])
	}
	if got, want := profile["surface_kind"], "documented_module"; got != want {
		t.Fatalf("semantic_profile[surface_kind] = %#v, want %#v", got, want)
	}
	if got, want := profile["docstring"], "Utilities for payments."; got != want {
		t.Fatalf("semantic_profile[docstring] = %#v, want %#v", got, want)
	}
	pythonSemantics, ok := resp["python_semantics"].(map[string]any)
	if !ok {
		t.Fatalf("resp[python_semantics] type = %T, want map[string]any", resp["python_semantics"])
	}
	if got, want := pythonSemantics["surface_kind"], "documented_module"; got != want {
		t.Fatalf("python_semantics[surface_kind] = %#v, want %#v", got, want)
	}
	signals, ok := pythonSemantics["signals"].([]any)
	if !ok {
		t.Fatalf("python_semantics[signals] type = %T, want []any", pythonSemantics["signals"])
	}
	if len(signals) != 1 || signals[0] != "docstring" {
		t.Fatalf("python_semantics[signals] = %#v, want [docstring]", signals)
	}
}

func TestGetEntityContextUsesGraphPythonDecoratedClassWithoutContent(t *testing.T) {
	t.Parallel()

	handler := &EntityHandler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if got, want := params["entity_id"], "class-decorators-1"; got != want {
					t.Fatalf("params[entity_id] = %#v, want %#v", got, want)
				}
				if want := "e.decorators as decorators"; !strings.Contains(cypher, want) {
					t.Fatalf("cypher = %q, want %q", cypher, want)
				}
				return map[string]any{
					"id":            "class-decorators-1",
					"labels":        []any{"Class"},
					"name":          "Logged",
					"file_path":     "src/models.py",
					"language":      "python",
					"start_line":    int64(4),
					"end_line":      int64(8),
					"repo_id":       "repo-1",
					"repo_name":     "repo-1",
					"decorators":    []any{"@tracked"},
					"relationships": []any{},
				}, nil
			},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/class-decorators-1/context", nil)
	req.SetPathValue("entity_id", "class-decorators-1")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	if got, want := resp["semantic_summary"], "Class Logged is decorated with @tracked."; got != want {
		t.Fatalf("resp[semantic_summary] = %#v, want %#v", got, want)
	}
	if got, want := resp["story"], "Class Logged is decorated with @tracked. Defined in src/models.py (python)."; got != want {
		t.Fatalf("resp[story] = %#v, want %#v", got, want)
	}
	pythonSemantics, ok := resp["python_semantics"].(map[string]any)
	if !ok {
		t.Fatalf("resp[python_semantics] type = %T, want map[string]any", resp["python_semantics"])
	}
	decorators, ok := pythonSemantics["decorators"].([]any)
	if !ok {
		t.Fatalf("python_semantics[decorators] type = %T, want []any", pythonSemantics["decorators"])
	}
	if len(decorators) != 1 || decorators[0] != "@tracked" {
		t.Fatalf("python_semantics[decorators] = %#v, want [@tracked]", decorators)
	}
	profile, ok := resp["semantic_profile"].(map[string]any)
	if !ok {
		t.Fatalf("resp[semantic_profile] type = %T, want map[string]any", resp["semantic_profile"])
	}
	if got, want := profile["surface_kind"], "decorated_class"; got != want {
		t.Fatalf("semantic_profile[surface_kind] = %#v, want %#v", got, want)
	}
	profileDecorators, ok := profile["decorators"].([]any)
	if !ok {
		t.Fatalf("semantic_profile[decorators] type = %T, want []any", profile["decorators"])
	}
	if len(profileDecorators) != 1 || profileDecorators[0] != "@tracked" {
		t.Fatalf("semantic_profile[decorators] = %#v, want [@tracked]", profileDecorators)
	}
}

func TestGetEntityContextUsesGraphPythonLambdaWithoutContent(t *testing.T) {
	t.Parallel()

	handler := &EntityHandler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if got, want := params["entity_id"], "lambda-1"; got != want {
					t.Fatalf("params[entity_id] = %#v, want %#v", got, want)
				}
				if want := "e.semantic_kind as semantic_kind"; !strings.Contains(cypher, want) {
					t.Fatalf("cypher = %q, want %q", cypher, want)
				}
				return map[string]any{
					"id":            "lambda-1",
					"labels":        []any{"Function"},
					"name":          "double",
					"file_path":     "src/lambda.py",
					"language":      "python",
					"start_line":    int64(4),
					"end_line":      int64(4),
					"repo_id":       "repo-1",
					"repo_name":     "repo-1",
					"semantic_kind": "lambda",
					"relationships": []any{},
				}, nil
			},
		},
	}

	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/lambda-1/context", nil)
	req.SetPathValue("entity_id", "lambda-1")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	if got, want := resp["semantic_summary"], "Function double is a lambda function."; got != want {
		t.Fatalf("resp[semantic_summary] = %#v, want %#v", got, want)
	}
	if got, want := resp["story"], "Function double is a lambda function. Defined in src/lambda.py (python)."; got != want {
		t.Fatalf("resp[story] = %#v, want %#v", got, want)
	}
	pythonSemantics, ok := resp["python_semantics"].(map[string]any)
	if !ok {
		t.Fatalf("resp[python_semantics] type = %T, want map[string]any", resp["python_semantics"])
	}
	if got, want := pythonSemantics["surface_kind"], "lambda_function"; got != want {
		t.Fatalf("python_semantics[surface_kind] = %#v, want %#v", got, want)
	}
	signals, ok := pythonSemantics["signals"].([]any)
	if !ok {
		t.Fatalf("python_semantics[signals] type = %T, want []any", pythonSemantics["signals"])
	}
	if len(signals) != 1 || signals[0] != "lambda" {
		t.Fatalf("python_semantics[signals] = %#v, want [lambda]", signals)
	}
}
