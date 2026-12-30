// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Scripted content store and servers for the code-search compute
// lane tests (satellite eshu-hq/eshu-api#393): a database/sql
// connector answering core's content-entity search statements with
// two rows, the production builder over it, and the reference
// answer helper. Emits no spans: span evidence comes from the
// shared test connector wrapper in the P-READ proof.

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

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

// codeSearchCanonicalBody is a valid search request naming a
// canonical repository id, the only selector class the dark lane
// resolves (Neo4j is nil; docs/decisions/code-flow-census.md
// records the restriction). No language and no exact flag: the
// handler takes the two-statement name+source path.
const codeSearchCanonicalBody = `{"query":"Handle","repo_id":"repository:r1"}`

// codeSearchNonCanonicalBody names a non-canonical repository id:
// core's own selector answers its 400 without touching the store.
const codeSearchNonCanonicalBody = `{"repo_id":"r1","query":"Handle"}`

// codeSearchNoMatchQuery is a query string no scripted row
// contains. The name and source legs answer zero rows for it, so
// the lane falls through the (nil-graph) graph path to the content
// fallback with an empty page — the only leg that consults the
// threaded ranker.
const codeSearchNoMatchQuery = "NoSuchEntityZZZ"

// codeSearchEmptyBody is a valid search request naming a canonical
// repository id with a query nothing matches: the lane answers the
// content-fallback empty page (200), consulting the threaded ranker
// on the empty page when one is set.
const codeSearchEmptyBody = `{"query":"NoSuchEntityZZZ","repo_id":"repository:r1"}`

// codeSearchDB is a database/sql connector that answers core's
// content-entity search statements with two scripted rows and counts
// statements. It lets the lane tests drive the REAL coreserve
// content reader and search handler without a server. err, when
// set, fails every statement. Metadata is NULL: the reader decodes
// it to nil.
type codeSearchDB struct {
	queries atomic.Int32
	err     error
}

func (d *codeSearchDB) Connect(context.Context) (driver.Conn, error) {
	return codeSearchDBConn{d}, nil
}
func (d *codeSearchDB) Driver() driver.Driver { return codeSearchDBDriver{} }

type codeSearchDBDriver struct{}

func (codeSearchDBDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeSearchDBConn struct{ d *codeSearchDB }

func (codeSearchDBConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeSearchDBConn) Close() error              { return nil }
func (codeSearchDBConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// CheckNamedValue accepts every argument as is (core binds a
// pgx exec-mode lead argument plus strings and limits).
func (codeSearchDBConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeSearchDBConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	switch {
	case strings.Contains(query, "ingestion_scopes"):
		// Repository catalog probe for a non-canonical selector:
		// zero rows, so the selector answers core's own
		// not-found. Eight columns, never scanned.
		return &codeSearchDBRows{cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}}, nil
	case strings.Contains(query, "entity_name ILIKE"):
		if codeSearchQueryMatchesNone(args) {
			return &codeSearchDBRows{}, nil
		}
		if strings.Contains(query, "indexed_at") {
			// SearchEntitiesByName selects indexed_at since #941; the
			// other name legs sharing this branch keep 10 columns.
			cols := []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata", "indexed_at"}
			return &codeSearchDBRows{cols: cols, rows: [][]driver.Value{
				append(codeSearchHandleRow(), nil), append(codeSearchRenderRow(), nil),
			}}, nil
		}
		return &codeSearchDBRows{rows: [][]driver.Value{codeSearchHandleRow(), codeSearchRenderRow()}}, nil
	case strings.Contains(query, "source_cache ILIKE"):
		if codeSearchQueryMatchesNone(args) {
			return &codeSearchDBRows{}, nil
		}
		return &codeSearchDBRows{rows: [][]driver.Value{codeSearchHandleRow()}}, nil
	default:
		return nil, errors.New("codeSearchDB: unexpected statement")
	}
}

// codeSearchQueryMatchesNone reports whether the bound statement
// args carry the no-match sentinel: the legs answer zero rows so
// the lane reaches the content fallback (and the threaded ranker)
// with an empty page.
func codeSearchQueryMatchesNone(args []driver.NamedValue) bool {
	for _, arg := range args {
		if s, ok := arg.Value.(string); ok && strings.Contains(s, codeSearchNoMatchQuery) {
			return true
		}
	}
	return false
}

// codeSearchHandleRow is the HandleOrder entity the name and source
// legs both return; codeSearchRenderRow is name-leg only.
func codeSearchHandleRow() []driver.Value {
	return []driver.Value{"entity-handle", "repository:r1", "orders/handle.go", "function", "HandleOrder", int64(10), int64(20), "go", "func HandleOrder() { handle the order }", nil}
}

func codeSearchRenderRow() []driver.Value {
	return []driver.Value{"entity-render", "repository:r1", "ui/render.go", "function", "renderApp", int64(1), int64(5), "go", "func renderApp() { render the app }", nil}
}

type codeSearchDBRows struct {
	rows [][]driver.Value
	cols []string
	pos  int
}

func (r *codeSearchDBRows) Columns() []string {
	if len(r.cols) != 0 {
		return r.cols
	}
	return []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata"}
}
func (r *codeSearchDBRows) Close() error { return nil }

func (r *codeSearchDBRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeSearchHandler mounts the real coreserve search handler over
// db through the production builder: the exact handler the boot
// attaches once the shared code-stores base lands.
func codeSearchHandler(t *testing.T, db *sql.DB, ranker codeSearchRanker) http.Handler {
	t.Helper()
	handler, err := buildCodeSearchHandler(db, ranker)
	if err != nil {
		t.Fatalf("buildCodeSearchHandler: %v", err)
	}
	if handler == nil {
		t.Fatal("buildCodeSearchHandler returned nil without error")
	}
	return handler
}

// codeSearchScriptedHandler is codeSearchHandler over a fresh
// scripted database, with the database for statement counts.
func codeSearchScriptedHandler(t *testing.T, queryErr error, ranker codeSearchRanker) (http.Handler, *codeSearchDB) {
	t.Helper()
	d := &codeSearchDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeSearchHandler(t, db, ranker), d
}

// codeSearchServer builds a server with the search lane ON over
// handler, a live stub core, and a counting transport. A nil
// handler leaves the lane unconfigured.
func codeSearchServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	if handler != nil {
		srv.WithCodeSearchHandler(handler)
	}
	return srv, srv.Handler(DefaultV0Sunset), core
}

// serveCodeSearchLane sends one shared-key search POST through
// handler.
func serveCodeSearchLane(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, codeSearchAuthedPost(target, body, accept))
	return rec
}

// codeSearchReferenceAnswer is what the pinned coreserve search
// handler writes for body when mounted directly, with core's
// shared principal injected the way the local lane injects it.
func codeSearchReferenceAnswer(t *testing.T, body, accept string, queryErr error, ranker codeSearchRanker) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeSearchScriptedHandler(t, queryErr, ranker)
	req := codeSearchAuthedPost(codeSearchPath, body, accept)
	req = req.WithContext(localquery.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeSearchComputeFlagParses pins the flag forms and that no
// sibling flag enables this lane.
