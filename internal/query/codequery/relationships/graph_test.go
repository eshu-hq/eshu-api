// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package relationships_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codemodel"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// fakeGraphReader adapts graph.FakeGraphReader to the field names this
// package's tests already use. 155 test files in package query build it with
// keyed literals, so the field names stay lowercase and those files are
// untouched.
//
// The dispatch rules themselves are NOT duplicated here. They live in
// testutil, which is where a handler family's tests reach them once the
// family moves out of this package for #6060 -- a symbol declared in a _test.go
// file cannot be imported across a package boundary, so a moved family could
// not otherwise use this fake. Two copies of the rules would drift, and a fake
// that no longer matches the real port keeps passing while guarding nothing.
type fakeGraphReader struct {
	run         func(context.Context, string, map[string]any) ([]map[string]any, error)
	runIncoming func(context.Context, string, map[string]any) ([]map[string]any, error)
	runSingle   func(context.Context, string, map[string]any) (map[string]any, error)
}

// delegate builds the shared fake from this adapter's fields.
func (f fakeGraphReader) delegate() graph.FakeGraphReader {
	return graph.FakeGraphReader{
		RunFn:         f.run,
		RunIncomingFn: f.runIncoming,
		RunSingleFn:   f.runSingle,
	}
}

func (f fakeGraphReader) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	return f.delegate().Run(ctx, cypher, params)
}

func (f fakeGraphReader) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	return f.delegate().RunSingle(ctx, cypher, params)
}

func TestHandleRelationshipsMatchesGraphEntityByExactName(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Neo4j: fakeGraphReader{
			run: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if !strings.Contains(cypher, "WHERE e.name = $name") {
					t.Fatalf("cypher = %q, want exact name lookup", cypher)
				}
				if got, want := params["name"], "handlePayment"; got != want {
					t.Fatalf("params[name] = %#v, want %#v", got, want)
				}
				return []map[string]any{
					{
						"id":         "function-1",
						"name":       "handlePayment",
						"labels":     []any{"Function"},
						"file_path":  "src/payments.ts",
						"repo_id":    "repo-1",
						"repo_name":  "payments",
						"language":   "typescript",
						"start_line": int64(10),
						"end_line":   int64(32),
						"outgoing": []any{
							map[string]any{
								"direction":   "outgoing",
								"type":        "CALLS",
								"target_name": "chargeCard",
								"target_id":   "function-2",
							},
						},
						"incoming": []any{},
					},
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/relationships",
		bytes.NewBufferString(`{"name":"handlePayment","direction":"outgoing","relationship_type":"CALLS"}`),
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
	if got, want := resp["entity_id"], "function-1"; got != want {
		t.Fatalf("resp[entity_id] = %#v, want %#v", got, want)
	}
	outgoing, ok := resp["outgoing"].([]any)
	if !ok {
		t.Fatalf("resp[outgoing] type = %T, want []any", resp["outgoing"])
	}
	if len(outgoing) != 1 {
		t.Fatalf("len(resp[outgoing]) = %d, want 1", len(outgoing))
	}
	incoming, ok := resp["incoming"].([]any)
	if !ok {
		t.Fatalf("resp[incoming] type = %T, want []any", resp["incoming"])
	}
	if len(incoming) != 0 {
		t.Fatalf("len(resp[incoming]) = %d, want 0", len(incoming))
	}
}

func TestHandleRelationshipsScopesExactNameLookupToRepoWhenProvided(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Neo4j: fakeGraphReader{
			runSingle: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
				if !strings.Contains(cypher, "e.name = $name") {
					t.Fatalf("cypher = %q, want exact name lookup", cypher)
				}
				// Issue #6786 defect 2: the repo scope is now expressed by
				// anchoring the MATCH itself on the repository
				// (REPO_CONTAINS -> CONTAINS -> e) rather than a backward
				// multi-hop EXISTS filter, which NornicDB v1.3.3 silently
				// ignores. repo_id binds as an inline map property inside
				// the anchor's MATCH pattern.
				if !strings.Contains(cypher, "MATCH (anchorRepo:Repository {id: $repo_id})-[:REPO_CONTAINS]->(anchorFile:File)-[:CONTAINS]->(e)") {
					t.Fatalf("cypher = %q, want repo-anchored entity resolution", cypher)
				}
				if strings.Contains(cypher, "EXISTS") {
					t.Fatalf("cypher = %q, must not fall back to an EXISTS filter", cypher)
				}
				if got, want := params["name"], "handlePayment"; got != want {
					t.Fatalf("params[name] = %#v, want %#v", got, want)
				}
				if got, want := params["repo_id"], "repo-2"; got != want {
					t.Fatalf("params[repo_id] = %#v, want %#v", got, want)
				}
				return map[string]any{
					"id":         "function-2",
					"name":       "handlePayment",
					"labels":     []any{"Function"},
					"file_path":  "src/payments.ts",
					"repo_id":    "repo-2",
					"repo_name":  "payments",
					"language":   "typescript",
					"start_line": int64(10),
					"end_line":   int64(32),
					"outgoing": []any{
						map[string]any{
							"direction":   "outgoing",
							"type":        "CALLS",
							"target_name": "chargeCard",
							"target_id":   "function-3",
						},
					},
					"incoming": []any{},
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/relationships",
		bytes.NewBufferString(`{"name":"handlePayment","repo_id":"repo-2","direction":"outgoing","relationship_type":"CALLS"}`),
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
	if got, want := resp["repo_id"], "repo-2"; got != want {
		t.Fatalf("resp[repo_id] = %#v, want %#v", got, want)
	}
}

func TestRelationshipGraphRowCypherAvoidsDuplicateRepoNameAndVariableReuse(t *testing.T) {
	t.Parallel()

	cypher := codemodel.RelationshipGraphRowCypherFromAnchorFiltered("MATCH (e) WHERE e.id = $entity_id", querycontract.RepositoryAccessFilter{AllScopes: true}, "both", "")

	if got, want := strings.Count(cypher, " as repo_name"), 1; got != want {
		t.Fatalf("strings.Count(cypher, \" as repo_name\") = %d, want %d; cypher=%q", got, want, cypher)
	}
	if matched, err := regexp.MatchString(`,\s*,`, cypher); err != nil {
		t.Fatalf("regexp.MatchString() error = %v, want nil", err)
	} else if matched {
		t.Fatalf("cypher contains a duplicated projection separator: %q", cypher)
	}
	for _, fragment := range []string{
		"(repo:Repository)",
		"(e)-[outgoingRel]->(target)",
		"(source)-[incomingRel]->(e)",
		"type(outgoingRel)",
		"type(incomingRel)",
	} {
		if !strings.Contains(cypher, fragment) {
			t.Fatalf("cypher = %q, want fragment %q", cypher, fragment)
		}
	}
	for _, fragment := range []string{
		"(r:Repository)",
		"(e)-[r]->(target)",
		"(source)-[r2]->(e)",
		"type(r)",
		"type(r2)",
		"e.repo_name as repo_name",
	} {
		if strings.Contains(cypher, fragment) {
			t.Fatalf("cypher = %q, must not contain %q", cypher, fragment)
		}
	}
}

func TestHandleRelationshipsNormalizesGraphBackedTSXComponentCalls(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Neo4j: fakeGraphReader{
			runSingle: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
				return map[string]any{
					"id":         "function-1",
					"name":       "renderApp",
					"labels":     []any{"Function"},
					"file_path":  "src/App.tsx",
					"repo_id":    "repo-1",
					"repo_name":  "ui",
					"language":   "tsx",
					"start_line": int64(3),
					"end_line":   int64(8),
					"outgoing": []any{
						map[string]any{
							"direction":   "outgoing",
							"type":        "CALLS",
							"call_kind":   "jsx_component",
							"target_name": "ToolbarButton",
							"target_id":   "function-2",
						},
					},
					"incoming": []any{},
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/relationships",
		bytes.NewBufferString(`{"entity_id":"function-1","direction":"outgoing","relationship_type":"REFERENCES"}`),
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
	outgoing, ok := resp["outgoing"].([]any)
	if !ok || len(outgoing) != 1 {
		t.Fatalf("resp[outgoing] = %#v, want one normalized relationship", resp["outgoing"])
	}
	relationship, ok := outgoing[0].(map[string]any)
	if !ok {
		t.Fatalf("resp[outgoing][0] type = %T, want map[string]any", outgoing[0])
	}
	if got, want := relationship["type"], "REFERENCES"; got != want {
		t.Fatalf("relationship[type] = %#v, want %#v", got, want)
	}
	if got, want := relationship["reason"], "jsx_component_call_kind"; got != want {
		t.Fatalf("relationship[reason] = %#v, want %#v", got, want)
	}
	if got, want := relationship["target_name"], "ToolbarButton"; got != want {
		t.Fatalf("relationship[target_name] = %#v, want %#v", got, want)
	}
}

func TestHandleRelationshipsReturnsGraphBackedTSXComponentReferences(t *testing.T) {
	t.Parallel()

	handler := &codequery.CodeHandler{
		Neo4j: fakeGraphReader{
			runSingle: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
				return map[string]any{
					"id":         "function-1",
					"name":       "renderApp",
					"labels":     []any{"Function"},
					"file_path":  "src/App.tsx",
					"repo_id":    "repo-1",
					"repo_name":  "ui",
					"language":   "tsx",
					"start_line": int64(3),
					"end_line":   int64(8),
					"outgoing": []any{
						map[string]any{
							"direction":   "outgoing",
							"type":        "REFERENCES",
							"call_kind":   "jsx_component",
							"reason":      "jsx_component_reference",
							"target_name": "ToolbarButton",
							"target_id":   "function-2",
						},
					},
					"incoming": []any{},
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/relationships",
		bytes.NewBufferString(`{"entity_id":"function-1","direction":"outgoing","relationship_type":"REFERENCES"}`),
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
	outgoing, ok := resp["outgoing"].([]any)
	if !ok || len(outgoing) != 1 {
		t.Fatalf("resp[outgoing] = %#v, want one graph-backed relationship", resp["outgoing"])
	}
	relationship, ok := outgoing[0].(map[string]any)
	if !ok {
		t.Fatalf("resp[outgoing][0] type = %T, want map[string]any", outgoing[0])
	}
	if got, want := relationship["type"], "REFERENCES"; got != want {
		t.Fatalf("relationship[type] = %#v, want %#v", got, want)
	}
	if got, want := relationship["reason"], "jsx_component_reference"; got != want {
		t.Fatalf("relationship[reason] = %#v, want %#v", got, want)
	}
}
