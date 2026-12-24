// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codemodel"
)

func TestHandleRelationshipStoryGuidesTransitiveDirection(t *testing.T) {
	t.Parallel()

	handler := &CodeHandler{}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/relationships/story",
		bytes.NewBufferString(`{"entity_id":"function-root","include_transitive":true}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusBadRequest; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "set direction to incoming or outgoing when include_transitive is true") {
		t.Fatalf("body = %q, want explicit direction guidance", w.Body.String())
	}
}

func TestHandleRelationshipStoryRejectsTransitiveOffset(t *testing.T) {
	t.Parallel()

	handler := &CodeHandler{}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/relationships/story",
		bytes.NewBufferString(`{"entity_id":"function-root","direction":"outgoing","include_transitive":true,"offset":25}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusBadRequest; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "include_transitive requires offset 0") {
		t.Fatalf("body = %q, want transitive offset error", w.Body.String())
	}
}

func TestNornicDBRelationshipStoryCypherUsesAnchoredPatternAndPagination(t *testing.T) {
	t.Parallel()

	cypher, params := nornicDBRelationshipStoryGraphCypher(
		codemodel.RelationshipStoryRequest{
			EntityID:         "function-root",
			RelationshipType: "CALLS",
			Limit:            25,
		},
		"function-root",
		"Function",
		"uid",
		"outgoing",
		repositoryAccessFilter{AllScopes: true},
	)

	for _, fragment := range []string{
		"MATCH (anchor:Function {uid: $entity_id})-[rel:CALLS]->(target)",
		"ORDER BY target.name, target.id, target.uid",
		"SKIP $offset",
		"LIMIT $limit",
	} {
		if !strings.Contains(cypher, fragment) {
			t.Fatalf("cypher = %q, want fragment %q", cypher, fragment)
		}
	}
	if strings.Contains(cypher, codemodel.GraphEntityIDPredicate("anchor", "$entity_id")) {
		t.Fatalf("cypher = %q, must not use broad id-or-uid predicate", cypher)
	}
	if got, want := params["limit"], 26; got != want {
		t.Fatalf("params[limit] = %#v, want %#v", got, want)
	}
}
