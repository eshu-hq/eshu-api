// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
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

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const compareTarget = "/api/v0/compare/environments"

type compareWorkload struct {
	id, name, kind, repoID string
}

type compareInstance struct {
	id, name, kind, env, workloadID string
}

type compareResource struct {
	instanceID, id, name, env, kind, provider, resourceType, dataType string
	confidence                                                        float64
	reason                                                            string
}

type compareContentFile struct {
	repoID, relativePath, commitSHA, content, contentHash string
	lineCount                                             int64
	language, artifactType                                string
}

// compareFakeGraph serves all 4 compare Cypher statements (C1..C4)
// from a canned graph world, optionally recording statements.
type compareFakeGraph struct {
	mu        sync.Mutex
	workloads []compareWorkload
	instances []compareInstance
	resources []compareResource
	stmts     []string
	fail      map[string]error
	noRecord  bool
}

func newCompareFakeGraph() *compareFakeGraph {
	return &compareFakeGraph{
		workloads: []compareWorkload{
			{id: "workload:repo-1:orders", name: "orders", kind: "service", repoID: "repo-1"},
			{id: "workload:repo-2:billing", name: "billing", kind: "service", repoID: "repo-2"},
		},
		instances: []compareInstance{
			{id: "wi:orders:qa", name: "orders-qa", kind: "deployment", env: "qa", workloadID: "workload:repo-1:orders"},
			{id: "wi:orders:prod", name: "orders-prod", kind: "deployment", env: "prod", workloadID: "workload:repo-1:orders"},
			{id: "wi:billing:qa", name: "billing-qa", kind: "deployment", env: "qa", workloadID: "workload:repo-2:billing"},
			{id: "wi:billing:prod", name: "billing-prod", kind: "deployment", env: "prod", workloadID: "workload:repo-2:billing"},
		},
		resources: []compareResource{
			// orders qa: shared-db + qa-queue + filtered appsync key (excluded by C4)
			{instanceID: "wi:orders:qa", id: "cr:db-shared", name: "orders-db", env: "qa", kind: "rds", provider: "aws", confidence: 0.9, reason: "terraform"},
			{instanceID: "wi:orders:qa", id: "cr:qa-queue", name: "orders-qa-sqs", env: "qa", kind: "sqs", provider: "aws", confidence: 0.8, reason: "terraform"},
			{instanceID: "wi:orders:qa", id: "cr:appsync-key", name: "ignored-key", env: "qa", kind: "appsync", provider: "aws", resourceType: "aws_appsync_api_key", confidence: 1.0},
			// orders prod: shared-db + prod-cache
			{instanceID: "wi:orders:prod", id: "cr:db-shared", name: "orders-db", env: "prod", kind: "rds", provider: "aws", confidence: 0.9, reason: "terraform"},
			{instanceID: "wi:orders:prod", id: "cr:prod-cache", name: "orders-redis", env: "prod", kind: "elasticache", provider: "aws", confidence: 0.6, reason: "helm"},
			// billing qa & prod: identical resource
			{instanceID: "wi:billing:qa", id: "cr:billing-db", name: "billing-db", env: "qa", kind: "rds", provider: "aws", confidence: 1.0, reason: "terraform"},
			{instanceID: "wi:billing:prod", id: "cr:billing-db", name: "billing-db", env: "prod", kind: "rds", provider: "aws", confidence: 1.0, reason: "terraform"},
		},
	}
}

func (g *compareFakeGraph) statements() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.stmts...)
}

func (g *compareFakeGraph) NewReadSession(context.Context) graphread.Session {
	return &compareFakeSession{g: g}
}

func (g *compareFakeGraph) Close(context.Context) error { return nil }

type compareFakeSession struct{ g *compareFakeGraph }

func (s *compareFakeSession) Close(context.Context) error { return nil }

func (s *compareFakeSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g := s.g
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.noRecord {
		g.stmts = append(g.stmts, cypher)
	}
	for frag, err := range g.fail {
		if strings.Contains(cypher, frag) {
			return nil, err
		}
	}
	switch {
	case strings.Contains(cypher, "MATCH (w:Workload) WHERE w.id = $workload_id"):
		wid, _ := params["workload_id"].(string)
		for _, w := range g.workloads {
			if w.id == wid {
				return []map[string]any{{"id": w.id, "name": w.name, "kind": w.kind, "repo_id": w.repoID}}, nil
			}
		}
		return nil, nil
	case strings.Contains(cypher, "MATCH (w:Workload) WHERE w.name = $workload_name"):
		name, _ := params["workload_name"].(string)
		limit := compareParamInt(params, "limit", 50)
		var out []map[string]any
		for _, w := range g.workloads {
			if w.name == name {
				out = append(out, map[string]any{"id": w.id, "name": w.name, "kind": w.kind, "repo_id": w.repoID})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) < out[j]["id"].(string) })
		if len(out) > limit {
			out = out[:limit]
		}
		return out, nil
	case strings.Contains(cypher, "MATCH (i:WorkloadInstance)") && strings.Contains(cypher, "i.environment = $environment"):
		wid, _ := params["workload_id"].(string)
		env, _ := params["environment"].(string)
		for _, inst := range g.instances {
			if inst.workloadID == wid && inst.env == env {
				return []map[string]any{{
					"id": inst.id, "name": inst.name, "kind": inst.kind,
					"environment": inst.env, "workload_id": inst.workloadID,
				}}, nil
			}
		}
		return nil, nil
	case strings.Contains(cypher, "-[r:USES]->(c:CloudResource)"):
		instID, _ := params["instance_id"].(string)
		limit := compareParamInt(params, "limit", 50)
		var matched []compareResource
		for _, r := range g.resources {
			if r.instanceID != instID || r.resourceType == "aws_appsync_api_key" || r.dataType == "aws_appsync_api_key" {
				continue
			}
			matched = append(matched, r)
		}
		sort.Slice(matched, func(i, j int) bool {
			if matched[i].name != matched[j].name {
				return matched[i].name < matched[j].name
			}
			return matched[i].id < matched[j].id
		})
		if len(matched) > limit {
			matched = matched[:limit]
		}
		out := make([]map[string]any, 0, len(matched))
		for _, r := range matched {
			out = append(out, map[string]any{
				"id": r.id, "name": r.name, "environment": r.env,
				"kind": r.kind, "provider": r.provider,
				"confidence": r.confidence, "reason": r.reason,
			})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("compare graph fake: unexpected cypher %.120q", cypher)
	}
}

func (s *compareFakeSession) RunSingle(ctx context.Context, cypher string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	rows, err := s.Run(ctx, cypher, params, timeout)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func compareParamInt(params map[string]any, key string, def int) int {
	switch v := params[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	default:
		return def
	}
}

// compareFakePG serves ListStatement and GetFileStatement on
// content_files behind pgpools.WrapReadSpanConnector(..., "compare read").
type compareFakePG struct {
	mu       sync.Mutex
	files    []compareContentFile
	listHits []string
	getHits  []string
	listErr  error
	getErr   error
	noRecord bool
}

func newCompareFakePG() *compareFakePG {
	return &compareFakePG{
		files: []compareContentFile{
			{
				repoID: "repo-1", relativePath: "deploy/orders/staging.yaml", commitSHA: "sha-1",
				content: "environment: staging\nhost: orders.staging.example.com\n", contentHash: "h-1",
				lineCount: 2, language: "yaml", artifactType: "config",
			},
			{
				repoID: "repo-1", relativePath: "README.txt", commitSHA: "sha-1",
				content: "non-candidate file", contentHash: "h-2",
				lineCount: 1, language: "text", artifactType: "doc",
			},
		},
	}
}

func (p *compareFakePG) reads() (listHits, getHits []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.listHits...), append([]string(nil), p.getHits...)
}

func (p *compareFakePG) Connect(context.Context) (driver.Conn, error) {
	return comparePGConn{p: p}, nil
}
func (p *compareFakePG) Driver() driver.Driver { return comparePGDriver{} }

type comparePGDriver struct{}

func (comparePGDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector only") }

type comparePGConn struct{ p *compareFakePG }

func (comparePGConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (comparePGConn) Close() error                             { return nil }
func (comparePGConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (comparePGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c comparePGConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	p := c.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.Contains(query, "FROM content_files") {
		return nil, fmt.Errorf("compare pg fake: unexpected sql %.120q", query)
	}
	repoID, _ := args[0].Value.(string)
	if strings.Contains(query, "AND relative_path = $2") {
		relPath, _ := args[1].Value.(string)
		if !p.noRecord {
			p.getHits = append(p.getHits, repoID+":"+relPath)
		}
		if p.getErr != nil {
			return nil, p.getErr
		}
		var rows [][]driver.Value
		for _, f := range p.files {
			if f.repoID == repoID && f.relativePath == relPath {
				// The single-file read also selects indexed_at (#941).
				rows = append(rows, []driver.Value{
					f.repoID, f.relativePath, f.commitSHA, f.content,
					f.contentHash, f.lineCount, f.language, f.artifactType, nil,
				})
			}
		}
		return &comparePGRows{rows: rows, cols: []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type", "indexed_at"}}, nil
	}
	if !p.noRecord {
		p.listHits = append(p.listHits, repoID)
	}
	if p.listErr != nil {
		return nil, p.listErr
	}
	var matched []compareContentFile
	for _, f := range p.files {
		if f.repoID == repoID {
			matched = append(matched, f)
		}
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].relativePath < matched[j].relativePath })
	if len(args) > 1 {
		if lim, ok := args[1].Value.(int64); ok && int(lim) < len(matched) {
			matched = matched[:int(lim)]
		}
	}
	rows := make([][]driver.Value, 0, len(matched))
	for _, f := range matched {
		rows = append(rows, []driver.Value{
			f.repoID, f.relativePath, f.commitSHA, "",
			f.contentHash, f.lineCount, f.language, f.artifactType,
		})
	}
	return &comparePGRows{rows: rows}, nil
}

type comparePGRows struct {
	rows [][]driver.Value
	cols []string
	idx  int
}

func (r *comparePGRows) Columns() []string {
	if len(r.cols) != 0 {
		return r.cols
	}
	return []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"}
}
func (*comparePGRows) Close() error { return nil }

func (r *comparePGRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func comparePGDB(tb testing.TB, pg *compareFakePG) *sql.DB {
	tb.Helper()
	db := sql.OpenDB(pgpools.WrapReadSpanConnector(pg, "compare read"))
	tb.Cleanup(func() { _ = db.Close() })
	return db
}

func compareLibraryOver(tb testing.TB, db *sql.DB, graph *compareFakeGraph) http.Handler {
	tb.Helper()
	var graphQuery localquery.GraphQuery
	if graph != nil {
		runner, err := graphread.NewQueryRunner(graph, graphread.Config{
			URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
			Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
		})
		if err != nil {
			tb.Fatalf("NewQueryRunner: %v", err)
		}
		graphQuery = runner
	}
	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graphQuery,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   localquery.QueryProfile("production"),
		GraphBackend:              localquery.GraphBackend("neo4j"),
	})
	if err != nil {
		tb.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

type compareCountingMux struct {
	http.Handler
	calls atomic.Int32
}

func (c *compareCountingMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.calls.Add(1)
	c.Handler.ServeHTTP(w, r)
}

type compareHarness struct {
	srv     *Server
	handler http.Handler
	core    *stubCore
	tel     *Telemetry
}

func newCompareHarness(tb testing.TB, library http.Handler, graphReady, dbReady bool) *compareHarness {
	tb.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(tb, core.handler())
	tb.Cleanup(upstream.Close)
	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).
		WithTelemetry(tel).
		WithCompareLibrary(library).
		WithCompareGraphReady(graphReady).
		WithCompareDBReady(dbReady)
	return &compareHarness{
		srv:     srv,
		handler: srv.Handler(DefaultV0Sunset),
		core:    core,
		tel:     tel,
	}
}

func serveCompareReq(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", "compare-parity-corr-id")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
