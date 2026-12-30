// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestHandleRelationshipsAcceptsEntityIDWithoutNameOrTarget pins the
// #13588 API contract: POST /api/v0/code/relationships with only
// entity_id (no name, and no target field, which is an MCP-tool input
// name the dispatch layer translates) resolves the anchor by id on the
// graph path. The paired negative case keeps the no-anchor refusal.
func TestHandleRelationshipsAcceptsEntityIDWithoutNameOrTarget(t *testing.T) {
	t.Parallel()

	handler := &CodeHandler{
		Profile: ProfileLocalAuthoritative,
		Neo4j: fakeGraphReader{
			runSingle: func(_ context.Context, _ string, params map[string]any) (map[string]any, error) {
				if params["entity_id"] != "entity:fn-1" {
					return nil, nil
				}
				return map[string]any{
					"id": "entity:fn-1", "name": "Render", "labels": []any{"Function"},
					"file_path": "src/render.ts", "repo_id": "repository:r_web", "repo_name": "web",
					"language": "typescript", "start_line": int64(1), "end_line": int64(9),
					"outgoing": []any{map[string]any{"type": "CALLS", "target_id": "entity:fn-2", "target_name": "Draw"}},
					"incoming": []any{},
				}, nil
			},
			run: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
				return nil, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships",
		bytes.NewBufferString(`{"entity_id":"entity:fn-1"}`))
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("entity_id-only status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if got := StringVal(envelope.Data, "entity_id"); got != "entity:fn-1" {
		t.Fatalf("entity_id = %q, want entity:fn-1; data=%v", got, envelope.Data)
	}
	if outgoing, _ := envelope.Data["outgoing"].([]any); len(outgoing) != 1 {
		t.Fatalf("outgoing = %v, want the one CALLS edge", envelope.Data["outgoing"])
	}

	// Negative pair: no anchor at all stays a 400.
	emptyReq := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships",
		bytes.NewBufferString(`{}`))
	emptyRec := httptest.NewRecorder()
	mux.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusBadRequest {
		t.Fatalf("no-anchor status = %d, want 400; body=%s", emptyRec.Code, emptyRec.Body.String())
	}
	if !strings.Contains(emptyRec.Body.String(), "entity_id or name is required") {
		t.Fatalf("no-anchor body = %s, want the entity_id-or-name refusal", emptyRec.Body.String())
	}
}

// TestHandleRelationshipStoryAcceptsEntityIDWithoutNameOrTarget pins the
// #13588 API contract on POST /api/v0/code/relationships/story: an
// entity_id-only request (no target or name) must resolve directly by
// entity_id and return the bounded story rows, while an anchorless
// request stays a 400.
func TestHandleRelationshipStoryAcceptsEntityIDWithoutNameOrTarget(t *testing.T) {
	t.Parallel()

	handler := &CodeHandler{
		Profile: ProfileLocalAuthoritative,
		Neo4j: fakeGraphReader{
			run: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if params["entity_id"] != "entity:fn-1" {
					return nil, nil
				}
				if strings.Contains(cypher, "'outgoing' as direction") {
					return []map[string]any{{
						"direction":      "outgoing",
						"type":           "CALLS",
						"edge_origin":    "direct_code_edge",
						"source_id":      "entity:fn-1",
						"source_name":    "Render",
						"source_repo_id": "repository:r_web",
						"target_id":      "entity:fn-2",
						"target_name":    "Draw",
						"target_repo_id": "repository:r_web",
					}}, nil
				}
				return nil, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships/story",
		bytes.NewBufferString(`{"entity_id":"entity:fn-1","relationship_type":"CALLS"}`))
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("story entity_id-only status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	resolution, _ := envelope.Data["target_resolution"].(map[string]any)
	if got := StringVal(resolution, "status"); got != "resolved" {
		t.Fatalf("target_resolution.status = %q, want resolved; data=%v", got, envelope.Data)
	}
	if got := StringVal(resolution, "entity_id"); got != "entity:fn-1" {
		t.Fatalf("target_resolution.entity_id = %q, want entity:fn-1; data=%v", got, envelope.Data)
	}
	if got := IntVal(envelope.Data, "count"); got != 1 {
		t.Fatalf("count = %d, want 1; data=%v", got, envelope.Data)
	}

	// Negative pair: no anchor at all stays a 400.
	emptyReq := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships/story",
		bytes.NewBufferString(`{}`))
	emptyRec := httptest.NewRecorder()
	mux.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusBadRequest {
		t.Fatalf("story no-anchor status = %d, want 400; body=%s", emptyRec.Code, emptyRec.Body.String())
	}
	if !strings.Contains(emptyRec.Body.String(), "entity_id or target is required") {
		t.Fatalf("story no-anchor body = %s, want the entity_id-or-target refusal", emptyRec.Body.String())
	}
}

// TestHandleRelationshipsRejectsWhitespaceEntityID13598 pins the
// whitespace-only anchor refusal: an entity_id of spaces names no
// entity, so it must answer 400 instead of reaching the graph read.
func TestHandleRelationshipsRejectsWhitespaceEntityID13598(t *testing.T) {
	t.Parallel()

	called := false
	handler := &CodeHandler{
		Profile: ProfileLocalAuthoritative,
		Neo4j: fakeGraphReader{
			runSingle: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
				called = true
				return nil, nil
			},
			run: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
				called = true
				return nil, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships",
		bytes.NewBufferString(`{"entity_id":"   "}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("whitespace entity_id status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	if called {
		t.Fatal("graph read ran for a whitespace-only entity_id")
	}
}

// TestHandleRelationshipsEntityIDPrecedenceOverName13598 proves that
// when both entity_id and name are supplied on POST /api/v0/code/relationships,
// the handler anchors strictly on entity_id and never calls name-target
// resolution (ResolveRelationshipsNameTarget) or a name-anchored Cypher query.
func TestHandleRelationshipsEntityIDPrecedenceOverName13598(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
	}{
		{"unscoped", `{"entity_id":"e1","name":"Foo"}`},
		{"repo_scoped", `{"entity_id":"e1","name":"Foo","repo_id":"repository:r_web"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				runCalls         int
				runSingleCalls   int
				lastSingleCypher string
				lastSingleParams map[string]any
			)
			contentStore := &relGrantContentStore{
				entities: []EntityContent{
					{EntityID: "foo-1", RepoID: "repository:r_web", RelativePath: "src/a.ts", EntityName: "Foo"},
					{EntityID: "foo-2", RepoID: "repository:r_web", RelativePath: "src/b.ts", EntityName: "Foo"},
				},
			}
			handler := &CodeHandler{
				Profile: ProfileLocalAuthoritative,
				Content: contentStore,
				Neo4j: fakeGraphReader{
					runSingle: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
						runSingleCalls++
						lastSingleCypher = cypher
						lastSingleParams = params
						if params["entity_id"] != "e1" {
							return nil, nil
						}
						return map[string]any{
							"id": "e1", "name": "Render", "labels": []any{"Function"},
							"file_path": "src/render.ts", "repo_id": "repository:r_web", "repo_name": "web",
							"language": "typescript", "start_line": int64(1), "end_line": int64(9),
							"outgoing": []any{map[string]any{"type": "CALLS", "target_id": "e2", "target_name": "Draw"}},
							"incoming": []any{},
						}, nil
					},
					run: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
						runCalls++
						return nil, nil
					},
				},
			}
			mux := http.NewServeMux()
			handler.Mount(mux)

			req := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships", bytes.NewBufferString(tc.body))
			req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			if runCalls != 0 {
				t.Fatalf("Neo4j.Run called %d times, want 0 (name Cypher must not run)", runCalls)
			}
			if runSingleCalls != 1 {
				t.Fatalf("Neo4j.RunSingle called %d times, want 1", runSingleCalls)
			}
			if got := lastSingleParams["entity_id"]; got != "e1" {
				t.Fatalf("RunSingle entity_id param = %v, want e1", got)
			}
			if _, hasName := lastSingleParams["name"]; hasName {
				t.Fatalf("RunSingle params unexpectedly included name: %v", lastSingleParams)
			}
			if !strings.Contains(lastSingleCypher, "$entity_id") || strings.Contains(lastSingleCypher, "e.name = $name") {
				t.Fatalf("RunSingle cypher did not anchor strictly on entity_id: %s", lastSingleCypher)
			}
			if contentStore.anyRepoReads != 0 || len(contentStore.repoReads) != 0 {
				t.Fatalf("ResolveRelationshipsNameTarget unexpectedly queried content store: anyRepo=%d repoReads=%v",
					contentStore.anyRepoReads, contentStore.repoReads)
			}
			var envelope struct {
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("decode envelope: %v", err)
			}
			if got := StringVal(envelope.Data, "entity_id"); got != "e1" {
				t.Fatalf("response entity_id = %q, want e1; data=%v", got, envelope.Data)
			}
			if got := StringVal(envelope.Data, "name"); got != "Render" {
				t.Fatalf("response name = %q, want Render; data=%v", got, envelope.Data)
			}
		})
	}
}
