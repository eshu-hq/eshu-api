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

// TestHandleSearchBundles_RequiresScope proves the handler rejects a request
// that supplies neither `query` nor `ecosystem` and never reaches the graph.
// Regression guard for #3506: an unscoped request used to scan and aggregate
// every :Package / version before LIMIT, violating the bounded read contract.
func TestHandleSearchBundles_RequiresScope(t *testing.T) {
	for name, body := range map[string]string{
		"empty body":        ``,
		"empty object":      `{}`,
		"blank query":       `{"query": "   "}`,
		"blank scope pair":  `{"query": "", "ecosystem": ""}`,
		"limit only":        `{"limit": 10}`,
		"unique_only":       `{"unique_only": true}`,
		"whitespace scopes": `{"query": " ", "ecosystem": "\t"}`,
	} {
		t.Run(name, func(t *testing.T) {
			queried := false
			stub := fakeGraphReader{
				run: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
					queried = true
					return nil, nil
				},
			}
			h := &CodeHandler{Neo4j: stub}

			req := httptest.NewRequest("POST", "/api/v0/code/bundles", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
			w := httptest.NewRecorder()

			h.handleSearchBundles(w, req)

			if got, want := w.Code, http.StatusBadRequest; got != want {
				t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
			}
			if queried {
				t.Fatalf("graph was queried for an unscoped bundle request; want bounded reject before scan")
			}
		})
	}
}

// TestHandleSearchBundles_UnscopedReturnsEnvelopeError proves that when the
// caller accepts the canonical envelope (the MCP dispatch path does), an
// unscoped bundle request returns a ResponseEnvelope with a populated Error
// field rather than the plain {error, detail} body. #3520 follow-up: a
// non-envelope 400 on the MCP path is not recognized as a canonical envelope,
// so it degrades to a transport error instead of a structured IsError result.
func TestHandleSearchBundles_UnscopedReturnsEnvelopeError(t *testing.T) {
	queried := false
	stub := fakeGraphReader{
		run: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
			queried = true
			return nil, nil
		},
	}
	h := &CodeHandler{Neo4j: stub}

	req := httptest.NewRequest("POST", "/api/v0/code/bundles", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()

	h.handleSearchBundles(w, req)

	if got, want := w.Code, http.StatusBadRequest; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	if queried {
		t.Fatalf("graph was queried for an unscoped request; want bounded reject before scan")
	}
	var envelope ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if envelope.Error == nil {
		t.Fatalf("envelope.Error = nil, want populated error envelope; body=%s", w.Body.String())
	}
	if got, want := envelope.Error.Code, ErrorCodeInvalidArgument; got != want {
		t.Fatalf("envelope.Error.Code = %q, want %q", got, want)
	}
	if envelope.Error.Capability == "" {
		t.Fatalf("envelope.Error.Capability is empty, want bundle search capability")
	}
}

// TestSearchRegistryBundlesCypherAlwaysScoped proves the query builder never
// emits a bare whole-catalog scan: every produced query carries a selective
// predicate ($query or $ecosystem) ahead of the version aggregation, so a
// catalog-head scan-and-aggregate is impossible by construction.
func TestSearchRegistryBundlesCypherAlwaysScoped(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		ecosystem string
	}{
		{"query only", "react", ""},
		{"ecosystem only", "", "npm"},
		{"both", "react", "npm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cypher, params := searchRegistryBundlesCypher(tc.query, tc.ecosystem, false, false, 51, 0)
			hasQueryPredicate := strings.Contains(cypher, "$query")
			hasEcosystemPredicate := strings.Contains(cypher, "$ecosystem")
			if !hasQueryPredicate && !hasEcosystemPredicate {
				t.Fatalf("cypher = %q, want at least one selective predicate", cypher)
			}
			if tc.query != "" && params["query"] != tc.query {
				t.Fatalf("params[query] = %#v, want %#v", params["query"], tc.query)
			}
			if tc.ecosystem != "" && params["ecosystem"] != tc.ecosystem {
				t.Fatalf("params[ecosystem] = %#v, want %#v", params["ecosystem"], tc.ecosystem)
			}
		})
	}
}

// TestSearchRegistryBundlesCypherOrdering proves the ordering contract per
// shape: an ecosystem-pinned read orders by (name, uid), because every row
// shares the ecosystem; a query-only read must still order by ecosystem first.
func TestSearchRegistryBundlesCypherOrdering(t *testing.T) {
	pinned, _ := searchRegistryBundlesCypher("react", "npm", false, false, 51, 0)
	if !strings.Contains(pinned, "ORDER BY p.normalized_name, p.uid\nLIMIT $limit") {
		t.Fatalf("ecosystem-pinned cypher = %q, want ORDER BY p.normalized_name, p.uid", pinned)
	}
	open, _ := searchRegistryBundlesCypher("react", "", false, false, 51, 0)
	if !strings.Contains(open, "ORDER BY p.ecosystem, p.normalized_name, p.uid\nLIMIT $limit") {
		t.Fatalf("query-only cypher = %q, want ORDER BY p.ecosystem, p.normalized_name, p.uid", open)
	}
}

// TestHandleSearchBundles_EmptyResults proves the handler returns a bounded,
// non-truncated empty envelope rather than erroring when no bundles match.
func TestHandleSearchBundles_EmptyResults(t *testing.T) {
	stub := fakeGraphReader{
		run: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
			return nil, nil
		},
	}
	h := &CodeHandler{Neo4j: stub}

	body := `{"query": "does-not-exist"}`
	req := httptest.NewRequest("POST", "/api/v0/code/bundles", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()

	h.handleSearchBundles(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var envelope ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	resp, ok := envelope.Data.(map[string]any)
	if !ok {
		t.Fatalf("envelope data type = %T, want map", envelope.Data)
	}
	if got, want := resp["count"], float64(0); got != want {
		t.Fatalf("count = %#v, want %#v", got, want)
	}
	if got, want := resp["truncated"], false; got != want {
		t.Fatalf("truncated = %#v, want %#v", got, want)
	}
}

func TestHandleComplexityAcceptsFunctionNameSelector(t *testing.T) {
	t.Parallel()

	var calls int
	handler := &CodeHandler{
		Neo4j: &stubGraphReader{
			rows: nil,
		},
	}
	handler.Neo4j = fakeGraphReader{
		run: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			calls++
			switch calls {
			case 1:
				if got, want := params["entity_name"], "search"; got != want {
					t.Fatalf("params[entity_name] = %#v, want %#v", got, want)
				}
				if got, want := params["repo_id"], "repo-1"; got != want {
					t.Fatalf("params[repo_id] = %#v, want %#v", got, want)
				}
				if !strings.Contains(cypher, "e.name = $entity_name") {
					t.Fatalf("cypher = %q, want function-name lookup", cypher)
				}
				return []map[string]any{{
					"id":                  "function-1",
					"name":                "search",
					"labels":              []any{"Function"},
					"file_path":           "src/search.go",
					"repo_id":             "repo-1",
					"repo_name":           "catalog",
					"language":            "go",
					"start_line":          int64(8),
					"end_line":            int64(21),
					"outgoing_count":      int64(2),
					"incoming_count":      int64(1),
					"total_relationships": int64(3),
				}}, nil
			default:
				t.Fatalf("unexpected Run call %d", calls)
				return nil, nil
			}
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/complexity",
		bytes.NewBufferString(`{"function_name":"search","repo_id":"repo-1"}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	if got, want := calls, 1; got != want {
		t.Fatalf("Run call count = %d, want %d", got, want)
	}
}

func TestHandleComplexityListsMostComplexFunctionsWhenSelectorOmitted(t *testing.T) {
	t.Parallel()

	handler := &CodeHandler{
		Neo4j: fakeGraphReader{
			run: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				// A repo_id-scoped list seeds the walk from Repository (#7006:
				// the prior Function-first anchor paid a whole-corpus scan on
				// every repo-scoped call). See complexity_list_anchor_test.go.
				if !strings.Contains(cypher, "MATCH (repo:Repository)") {
					t.Fatalf("cypher = %q, want a Repository-first anchor for a repo_id-scoped list", cypher)
				}
				if !strings.Contains(cypher, "(f:File)-[:CONTAINS]->(e:Function)") {
					t.Fatalf("cypher = %q, want function-only complexity listing", cypher)
				}
				if !strings.Contains(cypher, "ORDER BY complexity DESC") {
					t.Fatalf("cypher = %q, want descending complexity order", cypher)
				}
				if got, want := params["repo_id"], "repo-1"; got != want {
					t.Fatalf("params[repo_id] = %#v, want %#v", got, want)
				}
				if got, want := params["limit"], 3; got != want {
					t.Fatalf("params[limit] = %#v, want %#v", got, want)
				}
				return []map[string]any{
					{
						"id":         "function-1",
						"name":       "search",
						"labels":     []any{"Function"},
						"file_path":  "src/search.go",
						"repo_id":    "repo-1",
						"repo_name":  "catalog",
						"language":   "go",
						"start_line": int64(8),
						"end_line":   int64(21),
						"complexity": int64(13),
					},
					{
						"id":         "function-2",
						"name":       "rank",
						"labels":     []any{"Function"},
						"file_path":  "src/rank.go",
						"repo_id":    "repo-1",
						"repo_name":  "catalog",
						"language":   "go",
						"start_line": int64(5),
						"end_line":   int64(17),
						"complexity": int64(9),
					},
				}, nil
			},
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/complexity",
		bytes.NewBufferString(`{"repo_id":"repo-1","limit":2}`),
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
	if !ok || len(results) != 2 {
		t.Fatalf("resp[results] = %#v, want 2 results", resp["results"])
	}
	first, ok := results[0].(map[string]any)
	if !ok {
		t.Fatalf("resp[results][0] type = %T, want map[string]any", results[0])
	}
	if got, want := first["complexity"], float64(13); got != want {
		t.Fatalf("first[complexity] = %#v, want %#v", got, want)
	}
}

// stubGraphReader is a test double for GraphReader.
type stubGraphReader struct {
	rows []map[string]any
	err  error
}

func (s *stubGraphReader) Run(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	return s.rows, s.err
}

func (s *stubGraphReader) RunSingle(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
	if len(s.rows) == 0 {
		return nil, s.err
	}
	return s.rows[0], s.err
}
