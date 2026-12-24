// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq
//nolint:filelength // Legacy mixed contract suite; this patch only removes an invalid stale-ID fallback test.

package metrics_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestHandleDeadCodeExcludesDecoratedEntities(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Neo4j: graph.FakeGraphReader{
			RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if got, want := params["repo_id"], "repo-1"; got != want {
					t.Fatalf("params[repo_id] = %#v, want %#v", got, want)
				}
				return []map[string]any{
					{
						"entity_id":  "function-1",
						"name":       "handler",
						"labels":     []any{"Function"},
						"file_path":  "src/routes.py",
						"repo_id":    "repo-1",
						"repo_name":  "payments",
						"language":   "python",
						"start_line": int64(10),
						"end_line":   int64(14),
					},
					{
						"entity_id":  "function-2",
						"name":       "helper",
						"labels":     []any{"Function"},
						"file_path":  "src/payments.py",
						"repo_id":    "repo-1",
						"repo_name":  "payments",
						"language":   "python",
						"start_line": int64(20),
						"end_line":   int64(30),
					},
				}, nil
			},
		},
		Content: content.FakeDeadCodeContentStore{
			Entities: map[string]querycontract.EntityContent{
				"function-1": {
					EntityID:     "function-1",
					RepoID:       "repo-1",
					RelativePath: "src/routes.py",
					EntityType:   "Function",
					EntityName:   "handler",
					Language:     "python",
					SourceCache:  "def handler(): pass",
					Metadata:     map[string]any{"decorators": []any{"@route"}},
				},
				"function-2": {
					EntityID:     "function-2",
					RepoID:       "repo-1",
					RelativePath: "src/payments.py",
					EntityType:   "Function",
					EntityName:   "helper",
					Language:     "python",
					SourceCache:  "def helper(): pass",
					Metadata:     map[string]any{"decorators": []any{"@cached"}},
				},
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/dead-code",
		bytes.NewBufferString(`{"repo_id":"repo-1","exclude_decorated_with":["@route"]}`),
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
		t.Fatalf("resp[results] type = %T, want []any", resp["results"])
	}
	if got, want := len(results), 1; got != want {
		t.Fatalf("len(resp[results]) = %d, want %d", got, want)
	}
	result, ok := results[0].(map[string]any)
	if !ok {
		t.Fatalf("resp[results][0] type = %T, want map[string]any", results[0])
	}
	if got, want := result["name"], "helper"; got != want {
		t.Fatalf("result[name] = %#v, want %#v", got, want)
	}
}

func TestHandleComplexityPreservesPythonGraphMetadataWithoutContent(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if got, want := params["entity_id"], "function-1"; got != want {
					t.Fatalf("params[entity_id] = %#v, want %#v", got, want)
				}
				if want := "e.decorators as decorators"; !strings.Contains(cypher, want) {
					t.Fatalf("cypher = %q, want %q", cypher, want)
				}
				if !strings.Contains(cypher, "e.docstring as docstring") {
					t.Fatalf("cypher = %q, want graph semantic projection", cypher)
				}
				return map[string]any{
					"id":                  "function-1",
					"name":                "handler",
					"labels":              []any{"Function"},
					"file_path":           "src/routes.py",
					"repo_id":             "repo-1",
					"repo_name":           "payments",
					"language":            "python",
					"start_line":          int64(10),
					"end_line":            int64(14),
					"outgoing_count":      int64(3),
					"incoming_count":      int64(1),
					"total_relationships": int64(4),
					"decorators":          []any{"@route"},
					"async":               true,
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/complexity",
		bytes.NewBufferString(`{"entity_id":"function-1"}`),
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
	if got, want := resp["semantic_summary"], "Function handler is async and uses decorators @route."; got != want {
		t.Fatalf("resp[semantic_summary] = %#v, want %#v", got, want)
	}
	pythonSemantics, ok := resp["python_semantics"].(map[string]any)
	if !ok {
		t.Fatalf("resp[python_semantics] type = %T, want map[string]any", resp["python_semantics"])
	}
	decorators, ok := pythonSemantics["decorators"].([]any)
	if !ok {
		t.Fatalf("python_semantics[decorators] type = %T, want []any", pythonSemantics["decorators"])
	}
	if len(decorators) != 1 || decorators[0] != "@route" {
		t.Fatalf("python_semantics[decorators] = %#v, want [@route]", decorators)
	}
	profile, ok := resp["semantic_profile"].(map[string]any)
	if !ok {
		t.Fatalf("resp[semantic_profile] type = %T, want map[string]any", resp["semantic_profile"])
	}
	if got, want := profile["surface_kind"], "decorated_async_function"; got != want {
		t.Fatalf("semantic_profile[surface_kind] = %#v, want %#v", got, want)
	}
	if got, want := profile["async"], true; got != want {
		t.Fatalf("semantic_profile[async] = %#v, want %#v", got, want)
	}
}

func TestHandleComplexityBuildsNonConflictingCypher(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if got, want := strings.Count(cypher, " as repo_name"), 1; got != want {
					t.Fatalf("strings.Count(cypher, \" as repo_name\") = %d, want %d; cypher=%q", got, want, cypher)
				}
				for _, fragment := range []string{
					"(repo:Repository)",
					"(e)-[outgoingRel]->()",
					"()-[incomingRel]->(e)",
					"count(DISTINCT outgoingRel)",
					"count(DISTINCT incomingRel)",
				} {
					if !strings.Contains(cypher, fragment) {
						t.Fatalf("cypher = %q, want fragment %q", cypher, fragment)
					}
				}
				for _, fragment := range []string{
					"(r:Repository)",
					"(e)-[r]->()",
					"()-[r2]->(e)",
					"count(DISTINCT r)",
					"count(DISTINCT r2)",
					"e.repo_name as repo_name",
				} {
					if strings.Contains(cypher, fragment) {
						t.Fatalf("cypher = %q, must not contain %q", cypher, fragment)
					}
				}
				if got, want := params["entity_id"], "function-1"; got != want {
					t.Fatalf("params[entity_id] = %#v, want %#v", got, want)
				}
				return map[string]any{
					"id":                  "function-1",
					"name":                "handler",
					"labels":              []any{"Function"},
					"file_path":           "src/routes.py",
					"repo_id":             "repo-1",
					"repo_name":           "payments",
					"language":            "python",
					"start_line":          int64(10),
					"end_line":            int64(14),
					"outgoing_count":      int64(1),
					"incoming_count":      int64(2),
					"total_relationships": int64(3),
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/complexity",
		bytes.NewBufferString(`{"entity_id":"function-1"}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
}

func TestHandleComplexityPreservesTypeScriptGraphMetadataWithoutContent(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if got, want := params["entity_id"], "class-ts-1"; got != want {
					t.Fatalf("params[entity_id] = %#v, want %#v", got, want)
				}
				for _, fragment := range []string{
					"e.type_parameters as type_parameters",
					"e.declaration_merge_group as declaration_merge_group",
					"e.declaration_merge_count as declaration_merge_count",
					"e.declaration_merge_kinds as declaration_merge_kinds",
					"e.decorators as decorators",
				} {
					if !strings.Contains(cypher, fragment) {
						t.Fatalf("cypher = %q, want %q", cypher, fragment)
					}
				}
				return map[string]any{
					"id":                      "class-ts-1",
					"name":                    "Service",
					"labels":                  []any{"Class"},
					"file_path":               "src/service.ts",
					"repo_id":                 "repo-1",
					"repo_name":               "payments",
					"language":                "typescript",
					"start_line":              int64(1),
					"end_line":                int64(12),
					"outgoing_count":          int64(3),
					"incoming_count":          int64(1),
					"total_relationships":     int64(4),
					"decorators":              []any{"@sealed"},
					"type_parameters":         []any{"T"},
					"declaration_merge_group": "Service",
					"declaration_merge_count": int64(2),
					"declaration_merge_kinds": []any{"class", "namespace"},
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/complexity",
		bytes.NewBufferString(`{"entity_id":"class-ts-1"}`),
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
	if got, want := resp["semantic_summary"], "Class Service participates in TypeScript declaration merging with namespace Service."; got != want {
		t.Fatalf("resp[semantic_summary] = %#v, want %#v", got, want)
	}
	typescriptSemantics, ok := resp["typescript_semantics"].(map[string]any)
	if !ok {
		t.Fatalf("resp[typescript_semantics] type = %T, want map[string]any", resp["typescript_semantics"])
	}
	if got, want := typescriptSemantics["decorators"], []any{"@sealed"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("typescript_semantics[decorators] = %#v, want %#v", got, want)
	}
	if got, want := typescriptSemantics["type_parameters"], []any{"T"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("typescript_semantics[type_parameters] = %#v, want %#v", got, want)
	}
	if got, want := typescriptSemantics["declaration_merge_group"], "Service"; got != want {
		t.Fatalf("typescript_semantics[declaration_merge_group] = %#v, want %#v", got, want)
	}
	profile, ok := resp["semantic_profile"].(map[string]any)
	if !ok {
		t.Fatalf("resp[semantic_profile] type = %T, want map[string]any", resp["semantic_profile"])
	}
	if got, want := profile["surface_kind"], "declaration_merge"; got != want {
		t.Fatalf("semantic_profile[surface_kind] = %#v, want %#v", got, want)
	}
}

func TestHandleCallChainReturnsShortestPath(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		GraphBackend: querycontract.GraphBackendNeo4j,
		Neo4j: graph.FakeGraphReader{
			RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if !strings.Contains(cypher, "SHORTEST 1 (start)") {
					t.Fatalf("cypher = %q, want shortest-path query", cypher)
				}
				if strings.Contains(cypher, "CALLS_FUNCTION") {
					t.Fatalf("cypher = %q, want canonical CALLS edges only", cypher)
				}
				if !strings.Contains(cypher, "){1,6}(end)") {
					t.Fatalf("cypher = %q, want bounded CALLS traversal", cypher)
				}
				if !strings.Contains(cypher, "RETURN [node IN nodes(path)") {
					t.Fatalf("cypher = %q, want projected node maps on the Neo4j path", cypher)
				}
				if !strings.Contains(cypher, "start.name = $start") {
					t.Fatalf("cypher = %q, want exact start-name predicate", cypher)
				}
				if !strings.Contains(cypher, "end.name = $end") {
					t.Fatalf("cypher = %q, want exact end-name predicate", cypher)
				}
				if got, want := params["start"], "wrapper"; got != want {
					t.Fatalf("params[start] = %#v, want %#v", got, want)
				}
				if got, want := params["end"], "helper"; got != want {
					t.Fatalf("params[end] = %#v, want %#v", got, want)
				}
				return []map[string]any{
					{
						"chain": []any{
							map[string]any{"id": "fn-1", "name": "wrapper", "labels": []any{"Function"}},
							map[string]any{"id": "fn-2", "name": "delegate", "labels": []any{"Function"}},
							map[string]any{"id": "fn-3", "name": "helper", "labels": []any{"Function"}},
						},
						"depth": int64(2),
					},
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/call-chain",
		bytes.NewBufferString(`{"start":"wrapper","end":"helper","max_depth":6}`),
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
	chains, ok := resp["chains"].([]any)
	if !ok {
		t.Fatalf("resp[chains] type = %T, want []any", resp["chains"])
	}
	if got, want := len(chains), 1; got != want {
		t.Fatalf("len(resp[chains]) = %d, want %d", got, want)
	}
}
