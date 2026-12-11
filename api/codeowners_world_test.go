// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const codeownersTarget = "/api/v0/codeowners/ownership"

// codeownersRule is one seeded DECLARES_CODEOWNER edge in the hermetic
// graph world.
type codeownersRule struct {
	repoID     string
	pattern    string
	sourcePath string
	orderIndex int
	ownerRef   string
}

// codeownersCorrFact is one seeded active service-catalog correlation
// fact in the hermetic PG world.
type codeownersCorrFact struct {
	factID  string
	payload map[string]any
}

// codeownersFakeGraph is a graphread.SessionFactory serving
// OwnershipCyphers (initial + 3 cursor queries) and
// LastMatchOwnerCypher from a canned rule slice, recording every
// rendered Cypher statement for corpus scanning and query counting.
type codeownersFakeGraph struct {
	mu    sync.Mutex
	rules []codeownersRule
	stmts []string
	fail  map[string]error
}

func newCodeownersFakeGraph() *codeownersFakeGraph {
	return &codeownersFakeGraph{
		rules: []codeownersRule{
			// repo-a: 4 rules including tie on (order_index, pattern) to
			// exercise all 3 keyset cursor branches + manifest precedence.
			{repoID: "repo-a", pattern: "*", sourcePath: ".github/CODEOWNERS", orderIndex: 0, ownerRef: "@org/default-a"},
			{repoID: "repo-a", pattern: "*", sourcePath: ".github/CODEOWNERS", orderIndex: 0, ownerRef: "@org/default-b"},
			{repoID: "repo-a", pattern: "/api/", sourcePath: ".github/CODEOWNERS", orderIndex: 0, ownerRef: "@org/api"},
			{repoID: "repo-a", pattern: "/docs/", sourcePath: ".github/CODEOWNERS", orderIndex: 2, ownerRef: "@org/docs"},
			// repo-b: 3 rules, no exact/derived PG correlation -> falls back
			// to CODEOWNERS last-match-wins (order_index DESC, team.ref ASC -> @org/zeta-a).
			{repoID: "repo-b", pattern: "*", sourcePath: "CODEOWNERS", orderIndex: 0, ownerRef: "@org/base"},
			{repoID: "repo-b", pattern: "/svc/", sourcePath: "CODEOWNERS", orderIndex: 5, ownerRef: "@org/zeta-b"},
			{repoID: "repo-b", pattern: "/svc/", sourcePath: "CODEOWNERS", orderIndex: 5, ownerRef: "@org/zeta-a"},
			// repo-derived: 1 rule + derived PG correlation.
			{repoID: "repo-derived", pattern: "*", sourcePath: "CODEOWNERS", orderIndex: 1, ownerRef: "@org/fallback"},
		},
	}
}

func (g *codeownersFakeGraph) statements() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.stmts...)
}

func (g *codeownersFakeGraph) NewReadSession(context.Context) graphread.Session {
	return &codeownersFakeSession{g: g}
}

func (g *codeownersFakeGraph) Close(context.Context) error { return nil }

type codeownersFakeSession struct{ g *codeownersFakeGraph }

func (s *codeownersFakeSession) Close(context.Context) error { return nil }

func (s *codeownersFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	g := s.g
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stmts = append(g.stmts, cypher)
	for frag, err := range g.fail {
		if strings.Contains(cypher, frag) {
			return nil, err
		}
	}
	repoID, _ := params["repo_id"].(string)
	if strings.Contains(cypher, "ORDER BY is_catch_all DESC") {
		return g.lastMatchRows(repoID), nil
	}
	if strings.Contains(cypher, "CloudResource") {
		return nil, nil
	}
	if strings.Contains(cypher, "UNWIND $repo_ids") {
		return g.hydrateRows(params), nil
	}
	if strings.Contains(cypher, "MATCH (repo:Repository)") && !strings.Contains(cypher, "DECLARES_CODEOWNER") {
		return g.bulkRepoRows(), nil
	}
	if !strings.Contains(cypher, "DECLARES_CODEOWNER") {
		return nil, fmt.Errorf("codeowners graph fake: unexpected cypher %.120q", cypher)
	}
	return g.ownershipRows(cypher, repoID, params), nil
}

func (s *codeownersFakeSession) RunSingle(ctx context.Context, cypher string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	rows, err := s.Run(ctx, cypher, params, timeout)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func (g *codeownersFakeGraph) lastMatchRows(repoID string) []map[string]any {
	var matched []codeownersRule
	for _, r := range g.rules {
		if r.repoID == repoID && r.ownerRef != "" {
			matched = append(matched, r)
		}
	}
	isCatchAll := func(p string) bool { return p == "*" || p == "/*" }
	sort.Slice(matched, func(i, j int) bool {
		ci, cj := isCatchAll(matched[i].pattern), isCatchAll(matched[j].pattern)
		if ci != cj {
			return ci
		}
		if matched[i].orderIndex != matched[j].orderIndex {
			return matched[i].orderIndex > matched[j].orderIndex
		}
		if matched[i].pattern != matched[j].pattern {
			return matched[i].pattern < matched[j].pattern
		}
		return matched[i].ownerRef < matched[j].ownerRef
	})
	if len(matched) == 0 {
		return nil
	}
	winIdx, winPat := matched[0].orderIndex, matched[0].pattern
	var refs []string
	for _, r := range matched {
		if r.orderIndex == winIdx && r.pattern == winPat {
			refs = append(refs, r.ownerRef)
		}
	}
	return []map[string]any{{"owner_refs": refs, "owner_ref": refs[0]}}
}

func (g *codeownersFakeGraph) hydrateRows(params map[string]any) []map[string]any {
	ids, _ := params["repo_ids"].([]string)
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []map[string]any
	for _, r := range g.rules {
		if !want[r.repoID] {
			continue
		}
		out = append(out, map[string]any{
			"repository_id":   r.repoID,
			"repository_name": r.repoID,
			"repo_slug":       "org/" + r.repoID,
			"remote_url":      "https://github.com/org/" + r.repoID,
			"pattern":         r.pattern,
			"source_path":     r.sourcePath,
			"order_index":     int64(r.orderIndex),
			"owner_ref":       r.ownerRef,
		})
	}
	return out
}

func (g *codeownersFakeGraph) bulkRepoRows() []map[string]any {
	seen := map[string]bool{}
	var ids []string
	for _, r := range g.rules {
		if !seen[r.repoID] {
			seen[r.repoID] = true
			ids = append(ids, r.repoID)
		}
	}
	sort.Strings(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]any{"repository_id": id, "repository_name": id})
	}
	return out
}

func (g *codeownersFakeGraph) ownershipRows(cypher, repoID string, params map[string]any) []map[string]any {
	limit := codeownersParamInt(params, "limit", 50)
	afterIdx := codeownersParamInt(params, "after_order_index", -1)
	afterPat, _ := params["after_pattern"].(string)
	afterRef, _ := params["after_ref"].(string)

	var matched []codeownersRule
	for _, r := range g.rules {
		if r.repoID != repoID {
			continue
		}
		switch {
		case strings.Contains(cypher, "team.ref > $after_ref"):
			if r.orderIndex != afterIdx || r.pattern != afterPat || r.ownerRef <= afterRef {
				continue
			}
		case strings.Contains(cypher, "rel.pattern > $after_pattern"):
			if r.orderIndex != afterIdx || r.pattern <= afterPat {
				continue
			}
		case strings.Contains(cypher, "rel.order_index > $after_order_index"):
			if r.orderIndex <= afterIdx {
				continue
			}
		}
		matched = append(matched, r)
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].orderIndex != matched[j].orderIndex {
			return matched[i].orderIndex < matched[j].orderIndex
		}
		if matched[i].pattern != matched[j].pattern {
			return matched[i].pattern < matched[j].pattern
		}
		return matched[i].ownerRef < matched[j].ownerRef
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]map[string]any, 0, len(matched))
	for _, r := range matched {
		out = append(out, map[string]any{
			"pattern":     r.pattern,
			"source_path": r.sourcePath,
			"order_index": int64(r.orderIndex),
			"owner_ref":   r.ownerRef,
		})
	}
	return out
}

func codeownersParamInt(params map[string]any, key string, def int) int {
	switch v := params[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	default:
		return def
	}
}

// codeownersFakePG scripts ListServiceCatalogCorrelationsQuery behind
// codeflowread.WrapConnectorWithName(..., codeownersread.ReadSpanName)
// so real postgresql/read spans fire on every request.
type codeownersFakePG struct {
	mu    sync.Mutex
	facts []codeownersCorrFact
	reads []string
	err   error
}

func newCodeownersFakePG() *codeownersFakePG {
	return &codeownersFakePG{
		facts: []codeownersCorrFact{
			// repo-a has an ambiguous row before an exact row: resolver must
			// skip ambiguous and pick exact ("team-catalog-a").
			{factID: "corr-01", payload: map[string]any{"repository_id": "repo-a", "owner_ref": "team-disputed", "outcome": "ambiguous"}},
			{factID: "corr-02", payload: map[string]any{"repository_id": "repo-a", "owner_ref": "team-catalog-a", "outcome": "exact"}},
			// repo-b only has a stale row -> skipped, falls back to CODEOWNERS.
			{factID: "corr-03", payload: map[string]any{"repository_id": "repo-b", "owner_ref": "team-stale", "outcome": "stale"}},
			// repo-derived matches via candidate_repository_ids with outcome "derived".
			{factID: "corr-04", payload: map[string]any{"candidate_repository_ids": []string{"repo-derived"}, "owner_ref": "team-derived", "outcome": "derived"}},
		},
	}
}

func (p *codeownersFakePG) repoReads() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.reads...)
}

func (p *codeownersFakePG) Connect(context.Context) (driver.Conn, error) {
	return codeownersPGConn{p: p}, nil
}

func (p *codeownersFakePG) Driver() driver.Driver { return codeownersPGDriver{} }

type codeownersPGDriver struct{}

func (codeownersPGDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeownersPGConn struct{ p *codeownersFakePG }

func (codeownersPGConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (codeownersPGConn) Close() error                             { return nil }
func (codeownersPGConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (codeownersPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeownersPGConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	p := c.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	if strings.Contains(query, "FROM ingestion_scopes") {
		p.reads = append(p.reads, "catalog")
		return codeownersCatalogRows(query), nil
	}
	if !strings.Contains(query, "FROM fact_records AS fact") {
		return nil, fmt.Errorf("codeowners pg fake: unexpected sql %.120q", query)
	}
	if len(args) == 6 {
		// ListServiceCatalogCorrelationsBatchQuery: return all matching facts.
		p.reads = append(p.reads, "batch")
		var rows [][]driver.Value
		for _, f := range p.facts {
			raw, _ := json.Marshal(f.payload)
			rows = append(rows, []driver.Value{f.factID, raw})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i][0].(string) < rows[j][0].(string) })
		return &codeownersPGRows{cols: []string{"fact_id", "payload"}, rows: rows}, nil
	}
	repoID := ""
	if len(args) > 4 {
		repoID, _ = args[4].Value.(string)
	}
	p.reads = append(p.reads, repoID)
	var rows [][]driver.Value
	for _, f := range p.facts {
		if repoID != "" && !codeownersFactMatchesRepo(f.payload, repoID) {
			continue
		}
		raw, _ := json.Marshal(f.payload)
		rows = append(rows, []driver.Value{f.factID, raw})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i][0].(string) < rows[j][0].(string) })
	return &codeownersPGRows{cols: []string{"fact_id", "payload"}, rows: rows}, nil
}

func codeownersCatalogRows(query string) *codeownersPGRows {
	withScope := strings.Contains(query, "scope_id\n")
	cols := []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote"}
	if withScope {
		cols = append(cols, "scope_id")
	}
	var rows [][]driver.Value
	for _, id := range []string{"repo-a", "repo-b", "repo-derived"} {
		row := []driver.Value{id, id, "", "", "https://github.com/org/" + id, "org/" + id, true}
		if withScope {
			row = append(row, "scope-"+id)
		}
		rows = append(rows, row)
	}
	return &codeownersPGRows{cols: cols, rows: rows}
}

func codeownersFactMatchesRepo(payload map[string]any, repoID string) bool {
	if r, _ := payload["repository_id"].(string); r == repoID {
		return true
	}
	if cands, ok := payload["candidate_repository_ids"].([]string); ok {
		for _, c := range cands {
			if c == repoID {
				return true
			}
		}
	}
	return false
}

type codeownersPGRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *codeownersPGRows) Columns() []string {
	if len(r.cols) > 0 {
		return r.cols
	}
	return []string{"fact_id", "payload"}
}
func (*codeownersPGRows) Close() error { return nil }

func (r *codeownersPGRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func codeownersPGDB(t *testing.T, pg *codeownersFakePG) *sql.DB {
	t.Helper()
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(pg, codeownersread.ReadSpanName))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func codeownersLibraryOver(t *testing.T, db *sql.DB, graph *codeownersFakeGraph) http.Handler {
	t.Helper()
	var graphQuery coreserve.GraphQuery
	if graph != nil {
		runner, err := graphread.NewQueryRunner(graph, graphread.Config{
			URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
			Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
		})
		if err != nil {
			t.Fatalf("NewQueryRunner: %v", err)
		}
		graphQuery = runner
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graphQuery,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

type codeownersCountingMux struct {
	http.Handler
	calls atomic.Int32
}

func (c *codeownersCountingMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.calls.Add(1)
	c.Handler.ServeHTTP(w, r)
}

type codeownersHarness struct {
	srv     *Server
	handler http.Handler
	core    *stubCore
	tel     *Telemetry
}

func newCodeownersHarness(t *testing.T, library http.Handler, graphReady, dbReady bool) *codeownersHarness {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).
		WithTelemetry(tel).
		WithCodeownersCompute(true).
		WithCodeownersLibrary(library).
		WithCodeownersGraphReady(graphReady).
		WithCodeownersDBReady(dbReady)
	return &codeownersHarness{
		srv:     srv,
		handler: srv.Handler(DefaultV0Sunset),
		core:    core,
		tel:     tel,
	}
}

func serveCodeownersReq(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("X-Correlation-ID", "codeowners-parity-corr-id")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
