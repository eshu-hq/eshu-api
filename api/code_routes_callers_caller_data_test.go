// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-graph routes-callers caller-data leg (satellite
// eshu-hq/eshu-api#392): the ON leg whose scripted graph returns a
// HANDLES_ROUTE edge, so the lane answers the exact 200 complete
// page with real handler data — never the unsupported page, never
// an invented body. Byte parity is against the directly mounted
// coreserve routes-callers handler on a twin scripted graph, and
// the leg drives the REAL production handler, proving the
// registered wave terminal routes the shared-key class locally.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// routeCallersEdgeGraph is a scripted coreserve.GraphQuery that
// answers the endpoint read with one endpoint row and the
// HANDLES_ROUTE handler read with one handler edge, and empties
// every follow-up read (label resolves to Function; both CALLS
// traversals and all three impact sets return no rows). It counts
// every Run and RunSingle call, so the leg pins eight reader calls
// per request with zero core contact. Every call emits one Neo4j
// read span through the context recorder, mirroring the
// per-statement span the graphread adapter records on the
// production path.
type routeCallersEdgeGraph struct {
	runs atomic.Int32
	err  error
}

func (g *routeCallersEdgeGraph) Run(ctx context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "routes-callers edge test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	if strings.Contains(cypher, "HANDLES_ROUTE") {
		return []map[string]any{{
			"endpoint_id":        "endpoint-1",
			"http_method":        "GET",
			"route_framework":    "express",
			"handler_id":         "handler-1",
			"handler_name":       "getDynamic",
			"handler_file_path":  "routes/dynamic.js",
			"handler_language":   "javascript",
			"handler_start_line": 10,
			"handler_end_line":   20,
		}}, nil
	}
	if strings.Contains(cypher, "MATCH (endpoint:Endpoint)") {
		return []map[string]any{{
			"endpoint_id": "endpoint-1",
			"path":        "/dynamic",
			"repo_id":     "repo-payments",
		}}, nil
	}
	return nil, nil
}

func (g *routeCallersEdgeGraph) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "routes-callers edge test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	return map[string]any{"label": "Function"}, nil
}

// codeRouteCallersEdgeReferenceAnswer is what the pinned coreserve
// routes-callers handler writes for the canonical body on a twin
// edge graph mounted directly, with core's shared principal
// injected the way the local lane injects it.
func codeRouteCallersEdgeReferenceAnswer(t *testing.T, accept string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeRouteCallers(mux, coreserve.CodeGraphDeps{
		GraphBackend: coreserve.GraphBackendNeo4j,
		Neo4j:        &routeCallersEdgeGraph{},
		Profile:      coreserve.QueryProfile("production"),
	}); err != nil {
		t.Fatalf("MountCodeRouteCallers: %v", err)
	}
	req := codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// TestCodeRouteCallersOnServesCallerData pins the ON caller-data
// path: byte parity with the directly mounted coreserve
// routes-callers handler in both negotiated shapes, eight graph
// reader calls per request (endpoint, handler edge, label, two
// directional traversals, three impact sets), and no core contact.
// The scripted graph carries a HANDLES_ROUTE edge, so the
// reference answer is the exact 200 complete page with the
// handler — asserted here, not invented.
func TestCodeRouteCallersOnServesCallerData(t *testing.T) {
	t.Parallel()

	graph := &routeCallersEdgeGraph{}
	handler := codeRouteCallersHandler(coreserve.GraphBackendNeo4j, coreserve.CodeGraphDeps{
		GraphBackend: coreserve.GraphBackendNeo4j,
		Neo4j:        graph,
		Profile:      coreserve.QueryProfile("production"),
	})
	if handler == nil {
		t.Fatal("codeRouteCallersHandler over the edge graph returned nil, want the mounted lane")
	}
	_, production, core, counter := codeRouteCallersServer(t, handler, nil)
	for _, accept := range []string{"", EnvelopeMIME} {
		want := codeRouteCallersEdgeReferenceAnswer(t, accept)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"status":"complete"`) {
			t.Fatalf("reference answer = %d %q, want a 200 complete caller page", want.Code, want.Body.String())
		}
		if !strings.Contains(want.Body.String(), `"truth_edge":"HANDLES_ROUTE"`) ||
			!strings.Contains(want.Body.String(), `"entity_id":"handler-1"`) {
			t.Fatalf("reference answer = %d %q, want the scripted HANDLES_ROUTE handler", want.Code, want.Body.String())
		}
		before := graph.runs.Load()
		rec := httptest.NewRecorder()
		production.ServeHTTP(rec, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, accept))
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("Accept %q: %d %q\nwant %d %q", accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := graph.runs.Load() - before; got != 8 {
			t.Errorf("Accept %q: graph reader calls = %d, want 8 (endpoint, handler, label, 2 directional, 3 impact)", accept, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "routes-callers caller-data ON success")
}
