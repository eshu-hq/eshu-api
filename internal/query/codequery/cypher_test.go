// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	neo4jdriver "github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// TestHandleVisualizeQuery_ReturnsGraphPacket locks issue #3485: the tool must
// execute the caller's read-only Cypher and return a real renderable subgraph
// (visualization packet with nodes and edges) derived from the result, not a
// dead hardcoded localhost:7474 browser URL.
func TestHandleVisualizeQuery_ReturnsGraphPacket(t *testing.T) {
	stub := fakeGraphReader{
		run: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if !strings.Contains(cypher, "LIMIT") {
				t.Fatalf("cypher = %q, want a bounded read-only query with LIMIT", cypher)
			}
			service := neo4jdriver.Node{
				ElementId: "node-service-1",
				Labels:    []string{"Service"},
				Props:     map[string]any{"name": "catalog"},
			}
			repo := neo4jdriver.Node{
				ElementId: "node-repo-1",
				Labels:    []string{"Repository"},
				Props:     map[string]any{"name": "catalog-repo"},
			}
			rel := neo4jdriver.Relationship{
				ElementId:      "rel-1",
				StartElementId: "node-service-1",
				EndElementId:   "node-repo-1",
				Type:           "DEPLOYED_FROM",
			}
			return []map[string]any{{"s": service, "r": repo, "rel": rel}}, nil
		},
	}
	h := &CodeHandler{Neo4j: stub}

	body := `{"cypher_query": "MATCH (s:Service)-[rel:DEPLOYED_FROM]->(r:Repository) RETURN s, r, rel LIMIT 10"}`
	req := httptest.NewRequest("POST", "/api/v0/code/visualize", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()

	h.handleVisualizeQuery(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	var envelope ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if envelope.Truth == nil {
		t.Fatal("truth envelope = nil, want graph-query capability")
	}
	if got, want := envelope.Truth.Capability, "visualization.graph_query"; got != want {
		t.Fatalf("truth capability = %q, want %q", got, want)
	}
	if got, want := envelope.Truth.Basis, TruthBasisAuthoritativeGraph; got != want {
		t.Fatalf("truth basis = %q, want %q", got, want)
	}
	resp, ok := envelope.Data.(map[string]any)
	if !ok {
		t.Fatalf("envelope data type = %T, want map", envelope.Data)
	}
	if _, dead := resp["url"]; dead {
		t.Fatalf("response still carries a dead browser url field: %v", resp["url"])
	}
	packet, ok := resp["visualization_packet"].(map[string]any)
	if !ok {
		t.Fatalf("resp[visualization_packet] type = %T, want map", resp["visualization_packet"])
	}
	if supported, _ := packet["supported"].(bool); !supported {
		t.Fatalf("packet supported = %v, want true: %#v", packet["supported"], packet)
	}
	nodes, ok := packet["nodes"].([]any)
	if !ok || len(nodes) != 2 {
		t.Fatalf("packet nodes = %#v, want 2 nodes", packet["nodes"])
	}
	edges, ok := packet["edges"].([]any)
	if !ok || len(edges) != 1 {
		t.Fatalf("packet edges = %#v, want 1 edge", packet["edges"])
	}
	edge, ok := edges[0].(map[string]any)
	if !ok {
		t.Fatalf("edge type = %T, want map", edges[0])
	}
	if got, want := edge["relationship"], "DEPLOYED_FROM"; got != want {
		t.Fatalf("edge relationship = %v, want %v", got, want)
	}
}

// TestHandleVisualizeQuery_EmptyResult locks the empty-result-set contract: an
// executed query that returns no graph rows yields an explicit unsupported
// packet rather than an error or a fabricated subgraph.
func TestHandleVisualizeQuery_EmptyResult(t *testing.T) {
	stub := fakeGraphReader{
		run: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
			return nil, nil
		},
	}
	h := &CodeHandler{Neo4j: stub}

	body := `{"cypher_query": "MATCH (n:Service) RETURN n LIMIT 10"}`
	req := httptest.NewRequest("POST", "/api/v0/code/visualize", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()

	h.handleVisualizeQuery(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var envelope ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	resp, ok := envelope.Data.(map[string]any)
	if !ok {
		t.Fatalf("envelope data type = %T, want map", envelope.Data)
	}
	packet, ok := resp["visualization_packet"].(map[string]any)
	if !ok {
		t.Fatalf("resp[visualization_packet] type = %T, want map", resp["visualization_packet"])
	}
	if supported, _ := packet["supported"].(bool); supported {
		t.Fatalf("packet supported = true, want false for empty result: %#v", packet)
	}
}

func TestHandleVisualizeQuery_RejectsMutations(t *testing.T) {
	h := &CodeHandler{Neo4j: &stubGraphReader{}}

	body := `{"cypher_query": "DELETE (n)"}`
	req := httptest.NewRequest("POST", "/api/v0/code/visualize", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	h.handleVisualizeQuery(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

// TestHandleVisualizeQuery_ErrorEnvelopeCarriesVisualizationCapability locks the
// failure-path capability contract: an invalid-Cypher rejection from the
// visualize tool must report the visualization.graph_query capability, not the
// read-only-cypher capability, so MCP/envelope clients see the error under the
// tool they actually called.
func TestHandleVisualizeQuery_ErrorEnvelopeCarriesVisualizationCapability(t *testing.T) {
	h := &CodeHandler{Neo4j: &stubGraphReader{}}

	body := `{"cypher_query": "DELETE (n)"}`
	req := httptest.NewRequest("POST", "/api/v0/code/visualize", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()

	h.handleVisualizeQuery(w, req)

	if got, want := w.Code, http.StatusBadRequest; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	var envelope ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid envelope JSON: %v", err)
	}
	if envelope.Error == nil {
		t.Fatalf("envelope error = nil, want invalid argument error")
	}
	if got, want := envelope.Error.Capability, "visualization.graph_query"; got != want {
		t.Fatalf("error capability = %q, want %q", got, want)
	}
}

// TestHandleVisualizeQuery_InnerLimitGetsTerminalCap locks the bounded-execution
// contract for inner-LIMIT queries (review P2): when the caller's Cypher carries
// only a non-terminal LIMIT (here in a WITH clause), the final result set is
// unbounded, so the handler must inject a terminal LIMIT before executing.
// Otherwise the live path Collects an unbounded result before slicing in memory.
func TestHandleVisualizeQuery_InnerLimitGetsTerminalCap(t *testing.T) {
	var executed string
	stub := fakeGraphReader{
		run: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			executed = cypher
			return nil, nil
		},
	}
	h := &CodeHandler{Neo4j: stub}

	body := `{"cypher_query": "MATCH (n) WITH n LIMIT 1 MATCH (m) RETURN m", "limit": 5}`
	req := httptest.NewRequest("POST", "/api/v0/code/visualize", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()

	h.handleVisualizeQuery(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	// The executed query must end with a terminal LIMIT that bounds the final
	// RETURN, not just the inner WITH ... LIMIT 1.
	trimmed := strings.TrimSpace(executed)
	if !strings.HasSuffix(strings.ToUpper(trimmed), "LIMIT 6") {
		t.Fatalf("executed query = %q, want a terminal LIMIT 6 (requested 5 + 1 probe) appended after the inner WITH LIMIT", executed)
	}
}

// TestBoundedVisualizationCypher_TerminalCap verifies the terminal-cap contract
// the live visualization path depends on: queries with no terminal LIMIT (none,
// or only an inner WITH LIMIT) get a terminal LIMIT appended; queries already
// terminally bounded are honored and enforced against the requested limit.
func TestBoundedVisualizationCypher_TerminalCap(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		query      string
		limit      int
		wantSuffix string // when set, executed query must end with this
		wantErr    bool
	}{
		{
			name:       "no limit appends terminal",
			query:      "MATCH (n) RETURN n",
			limit:      5,
			wantSuffix: "LIMIT 6",
		},
		{
			name:       "inner with-limit only appends terminal",
			query:      "MATCH (n) WITH n LIMIT 1 MATCH (m) RETURN m",
			limit:      5,
			wantSuffix: "LIMIT 6",
		},
		{
			name:       "terminal limit honored unchanged",
			query:      "MATCH (n) RETURN n LIMIT 3",
			limit:      5,
			wantSuffix: "LIMIT 3",
		},
		{
			name:       "inner and terminal limit keeps terminal",
			query:      "MATCH (n) WITH n LIMIT 1 MATCH (m) RETURN m LIMIT 4",
			limit:      5,
			wantSuffix: "LIMIT 4",
		},
		{
			name:    "terminal limit above requested rejected",
			query:   "MATCH (n) RETURN n LIMIT 9",
			limit:   5,
			wantErr: true,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, _, err := boundedVisualizationCypher(tc.query, tc.limit)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("boundedVisualizationCypher(%q) error = nil, want error", tc.query)
				}
				return
			}
			if err != nil {
				t.Fatalf("boundedVisualizationCypher(%q) error = %v, want nil", tc.query, err)
			}
			if !strings.HasSuffix(strings.ToUpper(strings.TrimSpace(got)), tc.wantSuffix) {
				t.Fatalf("boundedVisualizationCypher(%q) = %q, want suffix %q", tc.query, got, tc.wantSuffix)
			}
		})
	}
}

// TestHandleSearchBundles_SearchesRegistryPackages proves the bundle search
// queries the pre-indexed package registry catalog (:Package nodes) by package
// identity, not repository names. Regression guard for #3493: the handler used
// to run `MATCH (r:Repository) WHERE r.name CONTAINS $query`, returning repo
// names from a tool documented as a registry/SBOM bundle search.
func TestHandleSearchBundles_SearchesRegistryPackages(t *testing.T) {
	stub := fakeGraphReader{
		run: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "v.package_id IN $package_ids") {
				// The page's version counts arrive as their own statement.
				return []map[string]any{{"package_id": "pkg-1", "version_count": int64(3)}}, nil
			}
			if strings.Contains(cypher, ":Repository") || strings.Contains(cypher, "r.repo_id") {
				t.Fatalf("cypher = %q, want package registry bundle query, not repository-name search", cypher)
			}
			if !strings.Contains(cypher, ":Package") {
				t.Fatalf("cypher = %q, want :Package registry catalog match", cypher)
			}
			if !strings.Contains(cypher, "ORDER BY") || !strings.Contains(cypher, "LIMIT $limit") {
				t.Fatalf("cypher = %q, want deterministic bounded ordering", cypher)
			}
			if got, want := params["limit"], 2; got != want {
				t.Fatalf("params[limit] = %#v, want %#v", got, want)
			}
			if got, want := params["query"], "react"; got != want {
				t.Fatalf("params[query] = %#v, want %#v", got, want)
			}
			return []map[string]any{
				{"package_id": "pkg-1", "name": "react", "ecosystem": "npm", "registry": "npmjs", "namespace": "", "purl": "pkg:npm/react@18"},
				{"package_id": "pkg-2", "name": "react-dom", "ecosystem": "npm", "registry": "npmjs", "namespace": "", "purl": "pkg:npm/react-dom@18"},
			}, nil
		},
	}
	h := &CodeHandler{Neo4j: stub}

	body := `{"query": "react", "limit": 1}`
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
	bundles, ok := resp["bundles"].([]any)
	if !ok || len(bundles) != 1 {
		t.Fatalf("expected 1 bundle, got %v", resp["bundles"])
	}
	first, ok := bundles[0].(map[string]any)
	if !ok {
		t.Fatalf("bundle type = %T, want map", bundles[0])
	}
	if got, want := first["package_id"], "pkg-1"; got != want {
		t.Fatalf("bundle package_id = %#v, want %#v", got, want)
	}
	if got, want := first["version_count"], float64(3); got != want {
		t.Fatalf("bundle version_count = %#v, want %#v (from the separate count statement)", got, want)
	}
	if _, hasRepoID := first["repo_id"]; hasRepoID {
		t.Fatalf("bundle leaked repo_id field: %#v", first)
	}
	if got, want := resp["truncated"], true; got != want {
		t.Fatalf("truncated = %#v, want %#v", got, want)
	}
}

// TestHandleSearchBundles_ScopesByEcosystem proves the optional ecosystem scope
// is forwarded to the registry query so callers can bound the bundle catalog
// read to one package ecosystem (eshu-mcp-call-rigor: bounded, scoped reads).
func TestHandleSearchBundles_ScopesByEcosystem(t *testing.T) {
	stub := fakeGraphReader{
		run: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			if !strings.Contains(cypher, "$ecosystem") {
				t.Fatalf("cypher = %q, want ecosystem scope predicate", cypher)
			}
			if got, want := params["ecosystem"], "npm"; got != want {
				t.Fatalf("params[ecosystem] = %#v, want %#v", got, want)
			}
			return nil, nil
		},
	}
	h := &CodeHandler{Neo4j: stub}

	body := `{"query": "react", "ecosystem": "npm"}`
	req := httptest.NewRequest("POST", "/api/v0/code/bundles", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()

	h.handleSearchBundles(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}
