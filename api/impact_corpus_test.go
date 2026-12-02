// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Recorded-statement scanner corpus (arbiter ruling Required
// proof 3): a P1-style probe with a recording GraphQuery
// captures every statement the pinned handlers render for all
// 13 impact operations, and each recorded statement must scan
// zero-finding under the production scanner — so the scanner is
// proven against leaves that flip later, not just the pilot.
// Statements enter this proof only by being recorded from the
// real handlers; no pin Cypher is hand-copied here. The fake
// graph answers empty rows (and nil, nil for RunSingle, core's
// no-row shape), so resolvers that stop at an unresolved anchor
// record their first legs only; PG-first legs over the dead DB
// may record none, which the per-route counts disclose.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// recordingGraphQuery is a coreserve.GraphQuery that records
// every rendered statement and answers empty.
type recordingGraphQuery struct {
	mu    sync.Mutex
	stmts []string
}

func (g *recordingGraphQuery) Run(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stmts = append(g.stmts, cypher)
	return nil, nil
}

func (g *recordingGraphQuery) RunSingle(_ context.Context, cypher string, _ map[string]any) (map[string]any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stmts = append(g.stmts, cypher)
	return nil, nil
}

func (g *recordingGraphQuery) recorded() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]string, len(g.stmts))
	copy(out, g.stmts)
	return out
}

// corpusRoute is one operation's probe: handler-valid bodies
// from the census ("Valid differential bodies"), and whether
// the route is graph-only (must record at least one statement).
type corpusRoute struct {
	path      string
	bodies    []string
	graphOnly bool
}

var corpusRoutes = []corpusRoute{
	{"/api/v0/impact/blast-radius", []string{
		`{"target":"payments","target_type":"repository"}`,
		`{"target":"vpc","target_type":"terraform_module"}`,
		`{"target":"databases","target_type":"crossplane_xrd"}`,
		`{"target":"orders","target_type":"sql_table"}`,
	}, true},
	{"/api/v0/impact/change-surface", []string{`{"target":"payments","kind":"repository"}`}, true},
	{"/api/v0/impact/change-surface/investigate", []string{
		`{"repo_id":"repo_1","topic":"auth refresh"}`,
		`{"target":"payments","kind":"repository"}`,
	}, false},
	{"/api/v0/impact/contracts", []string{`{"provider_repo_id":"repo_1"}`}, true},
	{"/api/v0/impact/deployment-config-influence", []string{`{"service_name":"payments"}`}, false},
	{"/api/v0/impact/developer-change-plan", []string{
		`{"repo_id":"repo_1","changed_paths":["src/a.go"],"developer_intent":"refactor"}`,
		`{"target":"payments","kind":"repository","developer_intent":"refactor"}`,
	}, false},
	{"/api/v0/impact/entity-map", []string{`{"from":"payments","from_type":"repository"}`}, true},
	{"/api/v0/impact/explain-dependency-path", []string{`{"source":"repo_a","target":"repo_b"}`}, true},
	{"/api/v0/impact/pre-change", []string{
		`{"repo_id":"repo_1","changed_paths":["src/a.go"]}`,
		`{"target":"payments","kind":"repository"}`,
	}, false},
	{"/api/v0/impact/resource-investigation", []string{`{"resource_id":"res_1"}`}, true},
	{"/api/v0/impact/trace-deployment-chain", []string{`{"service_name":"payments"}`}, false},
	{"/api/v0/impact/trace-exposure-path", []string{
		`{"source_entity_id":"ent_1"}`,
		`{"source":"payments","repo_id":"repo_1"}`,
	}, false},
	{"/api/v0/impact/trace-resource-to-code", []string{`{"start":"res_1"}`}, true},
}

// TestImpactScannerCorpusAllRoutes drives all 13 operations
// through the standalone library mux over the recording graph
// and asserts the production scanner accepts every rendered
// statement. The wave table and the corpus table must name the
// same 13 paths.
func TestImpactScannerCorpusAllRoutes(t *testing.T) {
	t.Parallel()

	graph := &recordingGraphQuery{}
	mux := impactBlastMux(t, deadImpactDB(t), graph)

	wavePaths := map[string]bool{}
	for _, entry := range impactWave {
		wavePaths[entry.Path] = true
	}
	if len(corpusRoutes) != len(wavePaths) {
		t.Fatalf("corpus covers %d routes, wave holds %d", len(corpusRoutes), len(wavePaths))
	}

	total := 0
	for _, route := range corpusRoutes {
		if !wavePaths[route.path] {
			t.Errorf("corpus route %s is not on the wave", route.path)
			continue
		}
		start := len(graph.recorded())
		for _, body := range route.bodies {
			req := authedRequest(http.MethodPost, route.path)
			req.Body = io.NopCloser(strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			// Reachability, not success: the empty-graph and
			// dead-DB legs answer their handler verdicts. A mux
			// 404 would mean the route never mounted.
			if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
				t.Errorf("%s: mux 404, route not mounted", route.path)
			}
		}
		recorded := graph.recorded()[start:]
		total += len(recorded)
		t.Logf("%s recorded %d statement(s)", route.path, len(recorded))
		if route.graphOnly && len(recorded) == 0 {
			t.Errorf("%s: graph-only route recorded no statement", route.path)
		}
		for _, stmt := range recorded {
			if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
				t.Errorf("%s: production scanner refuses a rendered statement (findings %v): %q", route.path, findings, stmt)
			}
		}
	}
	if total == 0 {
		t.Fatal("corpus recorded no statements at all")
	}
	t.Logf("corpus total: %d recorded statements, all zero-finding", total)
}
