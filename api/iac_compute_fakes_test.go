// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Hermetic fixtures for the IaC findings lane (eshu-hq/eshu-api#230,
// #411–#414; census docs/decisions/iac-census.md): a scripted database
// that answers the IaC statement shapes (read-model readiness, the
// read-model and active-generation inventory search and facets, and the
// AWS runtime drift count and list), a graph fake that hydrates the
// candidate ids it is asked for, and the pinned coreserve library mux
// over both with the boot's deployment values. Like the secrets/IAM
// fake, the database does not evaluate SQL predicates: both parity legs
// run the same library over the same fakes, so byte parity holds
// whatever the filter, and the real predicate semantics are the live
// proof's job (cmd/eshu-api TestIaCResourcesCombinedLive).

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// iacFakeCandidate is one inventory candidate (entity_id, entity_name,
// generation_id).
type iacFakeCandidate struct{ id, name, gen string }

// iacFakeDeadRow is one materialized iac_reachability_rows record.
type iacFakeDeadRow struct {
	scopeID, genID, repoID, family, artifactPath, artifactName string
	reachability, finding                                      string
	confidence                                                 float64
	evidence, limitations                                      string
}

// iacFakeDeadRepo is one repository catalog entry in ingestion_scopes.
type iacFakeDeadRepo struct {
	id, name, slug, scopeID string
}

// iacFakeDeadFile is one content_files row (repo_id, relative_path, content).
type iacFakeDeadFile struct {
	path, content string
}

// iacFakeDB is the scripted database behind the library mux.
type iacFakeDB struct {
	// ready is the read-model readiness answer.
	ready bool
	// candidates answer both inventory search shapes.
	candidates []iacFakeCandidate
	// drift answers the drift list; its length is the drift count.
	drift []string
	// hasDeadRows answers HasLatestRows on iac_reachability_rows.
	hasDeadRows bool
	// deadRows answers Count/ListLatestCleanupFindings.
	deadRows []iacFakeDeadRow
	// deadRepos answers ListRepositories and MatchRepositories.
	deadRepos []iacFakeDeadRepo
	// deadFiles answers ListRepoFilePaths and GetFileBodies keyed by repo_id.
	deadFiles map[string][]iacFakeDeadFile
	// fail fails every statement with driver text that must not leak.
	fail bool
	// delay holds every statement, honoring the statement context.
	delay time.Duration

	queries atomic.Int64
}

// iacSeed is the shaped world: three candidates (a limit of 1 or 2
// truncates), a ready read model, and three drift findings.
func iacSeed() *iacFakeDB {
	return &iacFakeDB{
		ready: true,
		candidates: []iacFakeCandidate{
			{"tf-a", "aws_s3_bucket.a", ""},
			{"tf-b", "aws_s3_bucket.b", ""},
			{"tf-c", "module.network.aws_vpc.c", ""},
		},
		drift: []string{
			`{"arn":"arn:aws:s3:::bucket-a","finding_kind":"unmanaged_cloud_resource","management_status":"unmanaged","candidate_kind":"s3_bucket","confidence":0.9,"recommended_action":"import","missing_evidence":["terraform_state"]}`,
			`{"arn":"arn:aws:s3:::bucket-b","finding_kind":"orphaned_cloud_resource","management_status":"orphaned","candidate_kind":"s3_bucket","confidence":0.7}`,
			`{"arn":"arn:aws:ec2:us-east-1:123456789012:vpc/vpc-1","finding_kind":"unknown_cloud_resource","management_status":"unknown","confidence":0.4}`,
		},
	}
}

// Connect implements driver.Connector.
func (d *iacFakeDB) Connect(context.Context) (driver.Conn, error) { return iacFakeConn{d: d}, nil }

// Driver implements driver.Connector.
func (d *iacFakeDB) Driver() driver.Driver { return iacFakeDriver{d: d} }

type iacFakeDriver struct{ d *iacFakeDB }

func (f iacFakeDriver) Open(string) (driver.Conn, error) { return iacFakeConn(f), nil }

type iacFakeConn struct{ d *iacFakeDB }

func (iacFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("iac fake: no prepare")
}
func (iacFakeConn) Close() error { return nil }
func (iacFakeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("iac fake: no transactions")
}
func (iacFakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

// QueryContext answers one IaC statement by its shape.
func (c iacFakeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	d := c.d
	d.queries.Add(1)
	if d.delay > 0 {
		select {
		case <-time.After(d.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if d.fail {
		return nil, errors.New("iac fake: relation infra_resource_entities is unavailable on host internal-db-7")
	}
	limit := func() int {
		if len(args) == 0 {
			return -1
		}
		switch v := args[len(args)-1].Value.(type) {
		case int64:
			return int(v)
		case int:
			return v
		}
		return -1
	}
	switch {
	case strings.Contains(query, "infra_resource_entity_backfill_markers"):
		return &iacFakeRows{cols: []string{"exists"}, rows: [][]driver.Value{{d.ready}}}, nil
	case strings.Contains(query, "infra_resource_entity_dirty_repos"):
		// coreserve v0.9.25 readiness gate (migration 540 fence): readers
		// are ready when no repository waits for a fence repair. The
		// seeded read-model answer rides d.ready, as the marker gate did.
		return &iacFakeRows{cols: []string{"ready"}, rows: [][]driver.Value{{d.ready}}}, nil
	case strings.Contains(query, "facet_rank"):
		return &iacFakeRows{cols: []string{"dimension", "kind", "value", "item_count", "facet_rank"}, rows: [][]driver.Value{
			{"kind", "resource", "resource", int64(len(d.candidates)), int64(1)},
			{"provider", "resource", "aws", int64(len(d.candidates)), int64(1)},
			{"type", "resource", "aws_s3_bucket", int64(2), int64(1)},
		}}, nil
	case strings.Contains(query, "SELECT entity_id, entity_name, generation_id") ||
		strings.Contains(query, "SELECT current_iac.entity_id"):
		out := make([][]driver.Value, 0, len(d.candidates))
		for _, c := range d.candidates {
			out = append(out, []driver.Value{c.id, c.name, c.gen})
		}
		if n := limit(); n >= 0 && n < len(out) {
			out = out[:n]
		}
		return &iacFakeRows{cols: []string{"entity_id", "entity_name", "generation_id"}, rows: out}, nil
	case strings.Contains(query, "COUNT(*)") && strings.Contains(query, "fact_records AS fact"):
		return &iacFakeRows{cols: []string{"count"}, rows: [][]driver.Value{{int64(len(d.drift))}}}, nil
	case strings.Contains(query, "ORDER BY fact.observed_at"):
		observed := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
		out := make([][]driver.Value, 0, len(d.drift))
		for i, payload := range d.drift {
			out = append(out, []driver.Value{
				"drift-" + string(rune('a'+i)), "aws:123456789012:us-east-1:s3", "gen-1", "aws", observed, []byte(payload),
			})
		}
		return &iacFakeRows{cols: []string{"fact_id", "scope_id", "generation_id", "source_system", "observed_at", "payload"}, rows: out}, nil
	case strings.Contains(query, "COUNT(*)") && strings.Contains(query, "FROM iac_reachability_rows"):
		return &iacFakeRows{cols: []string{"count"}, rows: [][]driver.Value{{int64(len(d.deadRows))}}}, nil
	case strings.Contains(query, "SELECT row.scope_id, row.generation_id") && strings.Contains(query, "FROM iac_reachability_rows"):
		observed := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
		out := make([][]driver.Value, 0, len(d.deadRows))
		for _, r := range d.deadRows {
			out = append(out, []driver.Value{
				r.scopeID, r.genID, r.repoID, r.family, r.artifactPath, r.artifactName,
				r.reachability, r.finding, r.confidence, []byte(r.evidence), []byte(r.limitations),
				observed, observed,
			})
		}
		return &iacFakeRows{
			cols: []string{
				"scope_id", "generation_id", "repo_id", "family", "artifact_path",
				"artifact_name", "reachability", "finding", "confidence",
				"evidence", "limitations", "observed_at", "updated_at",
			},
			rows: out,
		}, nil
	case strings.Contains(query, "SELECT 1") && strings.Contains(query, "FROM iac_reachability_rows"):
		var out [][]driver.Value
		if d.hasDeadRows || len(d.deadRows) > 0 {
			out = [][]driver.Value{{int64(1)}}
		}
		return &iacFakeRows{cols: []string{"one"}, rows: out}, nil
	case strings.Contains(query, "FROM ingestion_scopes") && strings.Contains(query, "WHERE scope_kind = 'repository'") && strings.Contains(query, "scope_id = $1"):
		sel, _ := args[0].Value.(string)
		var out [][]driver.Value
		for _, r := range d.deadRepos {
			if sel == r.id || sel == r.name || sel == r.slug || sel == r.scopeID {
				out = append(out, []driver.Value{r.id, r.name, "", "", "", r.slug, false, r.scopeID})
			}
		}
		return &iacFakeRows{cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}, rows: out}, nil
	case strings.Contains(query, "FROM ingestion_scopes") && strings.Contains(query, "WHERE scope_kind = 'repository'"):
		out := make([][]driver.Value, 0, len(d.deadRepos))
		for _, r := range d.deadRepos {
			out = append(out, []driver.Value{r.id, r.name, "", "", "", r.slug, false})
		}
		return &iacFakeRows{cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote"}, rows: out}, nil
	case strings.Contains(query, "terraform_modules"):
		// coreserve v0.9.8 module metadata lookup: the seeded corpus has
		// no parsed terraform_modules entries, so no module resolves
		// source/version metadata and rows render exactly as before.
		return &iacFakeRows{cols: []string{"repo_id", "relative_path", "terraform_modules"}}, nil
	case strings.Contains(query, "SELECT relative_path, content") && strings.Contains(query, "FROM content_files"):
		repoID, _ := args[0].Value.(string)
		files := d.deadFiles[repoID]
		out := make([][]driver.Value, 0, len(files))
		for _, f := range files {
			out = append(out, []driver.Value{f.path, f.content})
		}
		return &iacFakeRows{cols: []string{"relative_path", "content"}, rows: out}, nil
	case strings.Contains(query, "SELECT relative_path") && strings.Contains(query, "FROM content_files"):
		repoID, _ := args[0].Value.(string)
		files := d.deadFiles[repoID]
		out := make([][]driver.Value, 0, len(files))
		for _, f := range files {
			out = append(out, []driver.Value{f.path})
		}
		if n := limit(); n >= 0 && n < len(out) {
			out = out[:n]
		}
		return &iacFakeRows{cols: []string{"relative_path"}, rows: out}, nil
	default:
		return nil, errors.New("iac fake: unscripted statement")
	}
}

type iacFakeRows struct {
	cols []string
	rows [][]driver.Value
	next int
}

func (r *iacFakeRows) Columns() []string { return r.cols }
func (*iacFakeRows) Close() error        { return nil }
func (r *iacFakeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

// iacGraphFake is a graphread SessionFactory behind the production
// QueryRunner (scanner, read-mode budget, bridged core error faces): it
// hydrates the candidate ids each statement binds, records every
// statement, and can fail with a session error or answer a disagreeing
// name (the census "graph disagrees" 500).
type iacGraphFake struct {
	err      error
	disagree bool
	// block holds every statement until its context ends and returns
	// the context error, as a stuck driver session would.
	block bool

	mu    sync.Mutex
	stmts []string
	calls atomic.Int64
}

func (g *iacGraphFake) NewReadSession(context.Context) graphread.Session { return iacGraphSession{g} }
func (g *iacGraphFake) Close(context.Context) error                      { return nil }

type iacGraphSession struct{ g *iacGraphFake }

func (s iacGraphSession) Close(context.Context) error { return nil }

func (s iacGraphSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	g := s.g
	g.calls.Add(1)
	g.mu.Lock()
	g.stmts = append(g.stmts, cypher)
	g.mu.Unlock()
	if g.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if g.err != nil {
		return nil, g.err
	}
	names := map[string]string{}
	for _, c := range iacSeed().candidates {
		names[c.id] = c.name
	}
	ids, _ := params["candidate_ids"].([]string)
	rows := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		name := names[id]
		if g.disagree {
			name += "-graph"
		}
		rows = append(rows, map[string]any{
			"id": id, "name": name, "resource_name": name, "type": "aws_s3_bucket", "provider": "aws",
			"resource_service": "s3", "resource_category": "storage", "repo_id": "repo-1",
			"relative_path": "main.tf", "line_number": int64(3), "generation_id": "",
		})
	}
	return rows, nil
}

// statements returns a copy of every Cypher statement the fake saw.
func (g *iacGraphFake) statements() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.stmts...)
}

// iacQueryRunner is the production QueryRunner over fake, derived by
// graphread.QueryRunner.ForFindingsLane, the same derivation
// findingsOpenGraph uses (findings span name and core's caller-deadline
// policy).
func iacQueryRunner(t testing.TB, fake *iacGraphFake) *graphread.QueryRunner {
	t.Helper()
	q, err := graphread.NewQueryRunner(fake, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return q.ForFindingsLane()
}

// iacSQLDB opens fake behind the production span connector, labeled
// exactly as findingsread.Open labels it.
func iacSQLDB(t testing.TB, fake *iacFakeDB) *sql.DB {
	t.Helper()
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(fake, "findings read"))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// iacMux builds the pinned library mux over db and graph with the boot's
// deployment values (production profile, neo4j backend, nil governance
// audit).
func iacMux(t testing.TB, db *sql.DB, graph coreserve.GraphQuery) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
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

// iacSeededMux is the library mux over fake and the production
// QueryRunner over graph.
func iacSeededMux(t testing.TB, fake *iacFakeDB, graph *iacGraphFake) http.Handler {
	t.Helper()
	return iacMux(t, iacSQLDB(t, fake), iacQueryRunner(t, graph))
}

// iacServer builds a dest server with the IaC flag ON over library, a
// live stub core, and a counting transport. dbReady and graphReady are
// the boot's readiness bits.
func iacServer(t testing.TB, library http.Handler, dbReady, graphReady bool) (*Server, http.Handler, *stubCore) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{IaC: true}).
		WithFindingsLibrary(library).WithFindingsDBReady(dbReady).WithFindingsGraphReady(graphReady)
	return srv, srv.Handler(DefaultV0Sunset), core
}

// iacRequest is one IaC call: method, target, and JSON body (POST only).
type iacRequest struct {
	name   string
	method string
	target string
	body   string
}

// serveIaC issues one call with a pinned correlation ID under the given
// credential headers (nil is the shared key).
func serveIaC(handler http.Handler, in iacRequest, accept string, headers map[string]string) *httptest.ResponseRecorder {
	req := authedRequest(in.method, in.target)
	if in.body != "" {
		req.Body = io.NopCloser(strings.NewReader(in.body))
		req.ContentLength = int64(len(in.body))
		req.Header.Set("Content-Type", "application/json")
	}
	if headers != nil {
		req.Header.Del("Authorization")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
