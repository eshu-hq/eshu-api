// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Scripted content store and servers for the code-symbol-search
// compute lane tests (satellite eshu-hq/eshu-api#396): a
// database/sql connector answering core's symbol-search statement
// with scripted rows, the production builder over it, and the
// reference answer helper. Emits no spans: span evidence comes from
// the shared test connector wrapper in the P-READ proof.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// codeSymbolSearchCanonicalBody is a valid symbol request naming a
// canonical repository id, the only selector class the dark lane
// resolves (Neo4j is nil; docs/decisions/code-flow-census.md
// records the restriction). The handler takes the single-statement
// symbol-aware path (SearchSymbols over content_entities).
const codeSymbolSearchCanonicalBody = `{"symbol":"renderApp","repo_id":"repository:r1"}`

// codeSymbolSearchNonCanonicalBody names a non-canonical repository
// id: core's own selector answers its 400 without touching the
// symbol query.
const codeSymbolSearchNonCanonicalBody = `{"symbol":"renderApp","repo_id":"r1"}`

// codeSymbolSearchDB is a database/sql connector that answers
// core's symbol-search statement with scripted rows and counts
// statements. It lets the lane tests drive the REAL coreserve
// content reader and symbol-search handler without a server. err,
// when set, fails every statement. Metadata is NULL: the reader
// decodes it to nil.
type codeSymbolSearchDB struct {
	queries atomic.Int32
	err     error
}

func (d *codeSymbolSearchDB) Connect(context.Context) (driver.Conn, error) {
	return codeSymbolSearchDBConn{d}, nil
}
func (d *codeSymbolSearchDB) Driver() driver.Driver { return codeSymbolSearchDBDriver{} }

type codeSymbolSearchDBDriver struct{}

func (codeSymbolSearchDBDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeSymbolSearchDBConn struct{ d *codeSymbolSearchDB }

func (codeSymbolSearchDBConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeSymbolSearchDBConn) Close() error              { return nil }
func (codeSymbolSearchDBConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// CheckNamedValue accepts every argument as is (core binds a
// pgx exec-mode lead argument plus strings and limits).
func (codeSymbolSearchDBConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeSymbolSearchDBConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	switch {
	case strings.Contains(query, "ingestion_scopes"):
		// Repository catalog probe for a non-canonical selector:
		// zero rows, so the selector answers core's own
		// not-found. Eight columns, never scanned.
		return &codeSymbolSearchDBRows{cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}}, nil
	case strings.Contains(query, "content_entities"):
		// The symbol-aware SearchSymbols leg: one name-matching
		// entity row.
		return &codeSymbolSearchDBRows{rows: [][]driver.Value{codeSymbolSearchRenderRow()}}, nil
	default:
		return nil, errors.New("codeSymbolSearchDB: unexpected statement")
	}
}

// codeSymbolSearchRenderRow is the renderApp entity the symbol leg
// returns.
func codeSymbolSearchRenderRow() []driver.Value {
	return []driver.Value{"entity-render", "repository:r1", "ui/render.go", "function", "renderApp", int64(1), int64(5), "go", "func renderApp() { render the app }", nil}
}

type codeSymbolSearchDBRows struct {
	rows [][]driver.Value
	cols []string
	pos  int
}

func (r *codeSymbolSearchDBRows) Columns() []string {
	if len(r.cols) != 0 {
		return r.cols
	}
	return []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata"}
}
func (r *codeSymbolSearchDBRows) Close() error { return nil }

func (r *codeSymbolSearchDBRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeSymbolSearchHandler mounts the real coreserve symbol-search
// handler over db through the production builder: the exact handler
// the boot attaches once the shared code-stores base lands.
func codeSymbolSearchHandler(t *testing.T, db *sql.DB, ranker codeSymbolSearchRanker) http.Handler {
	t.Helper()
	handler, err := buildCodeSymbolSearchHandler(db, ranker)
	if err != nil {
		t.Fatalf("buildCodeSymbolSearchHandler: %v", err)
	}
	if handler == nil {
		t.Fatal("buildCodeSymbolSearchHandler returned nil without error")
	}
	return handler
}

// codeSymbolSearchScriptedHandler is codeSymbolSearchHandler over a
// fresh scripted database, with the database for statement counts.
func codeSymbolSearchScriptedHandler(t *testing.T, queryErr error, ranker codeSymbolSearchRanker) (http.Handler, *codeSymbolSearchDB) {
	t.Helper()
	d := &codeSymbolSearchDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeSymbolSearchHandler(t, db, ranker), d
}

// codeSymbolSearchServer builds a server with the symbol-search
// lane ON over handler, a live stub core, and a counting transport.
// A nil handler leaves the lane unconfigured.
func codeSymbolSearchServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeSymbolSearchCompute(true)
	if handler != nil {
		srv.WithCodeSymbolSearchHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// serveCodeSymbolSearchLane sends one shared-key symbol-search POST
// through handler.
func serveCodeSymbolSearchLane(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, codeSearchAuthedPost(target, body, accept))
	return rec
}

// codeSymbolSearchReferenceAnswer is what the pinned coreserve
// symbol-search handler writes for body when mounted directly, with
// core's shared principal injected the way the local lane injects
// it: the reference bytes the lane must reproduce.
func codeSymbolSearchReferenceAnswer(t *testing.T, body, accept string, queryErr error, ranker codeSymbolSearchRanker) *httptest.ResponseRecorder {
	t.Helper()
	return codeSymbolSearchReferenceAnswerAt(t, codeSymbolSearchPath, body, accept, queryErr, ranker)
}

// codeSymbolSearchReferenceAnswerAt is codeSymbolSearchReferenceAnswer
// for an explicit target: the slash twin must reproduce exactly
// what the directly mounted handler writes for that same spelling.
func codeSymbolSearchReferenceAnswerAt(t *testing.T, target, body, accept string, queryErr error, ranker codeSymbolSearchRanker) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeSymbolSearchScriptedHandler(t, queryErr, ranker)
	req := codeSearchAuthedPost(target, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
