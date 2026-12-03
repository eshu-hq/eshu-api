// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence report scripted store (satellite
// eshu-hq/eshu-api#382, epic #69): a database/sql connector that
// answers core's divergence report statements — the phase-one
// code_function_fingerprint group-stats statements with one
// two-member exact group (renamed and drifted stat windows stay
// empty, the wrapper nominators re-read the same exact group), the
// phase-two fingerprint/content join with its two member rows —
// plus the satellite span connector the P-READ proof counts. It
// lets the lane tests drive the REAL coreserve report mount and
// handler without a server. It emits no spans itself: span evidence
// comes from the span connector wrapping it.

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

// codeDivergenceReportCanonicalBody is a valid report request
// naming a canonical repository id, the selector class the dark
// lane resolves without a catalog read. A non-canonical selector
// (repo name/slug) calls content.MatchRepositories, which the
// scripted database below answers with the one-row catalog mapping
// my-repo to repository:r1, so the name leg proves the catalog
// path without the boot's real pool.
const codeDivergenceReportCanonicalBody = `{"repo_id":"repository:r1"}`

// codeDivergenceReportNameBody is the same report request through
// the documented non-canonical selector: the repo name the catalog
// maps to repository:r1.
const codeDivergenceReportNameBody = `{"repo_id":"my-repo"}`

// codeDivergenceReportDB is a database/sql connector that answers
// core's divergence report statements: every fp_exact group-stats
// statement (exact content kind plus the wrapper nominators that
// re-read the exact column) returns the one two-member exact
// group; the fp_renamed stats stay empty; the fingerprint/content
// join returns the group's two member rows; fact_records (drifted
// stats) stays empty. Anything else is an unexpected statement. It
// counts statements so the lane proves store reads.
type codeDivergenceReportDB struct {
	queries atomic.Int32
	err     error
}

func (d *codeDivergenceReportDB) Connect(context.Context) (driver.Conn, error) {
	return codeDivergenceReportConn{d}, nil
}
func (d *codeDivergenceReportDB) Driver() driver.Driver { return codeDivergenceReportDriver{} }

type codeDivergenceReportDriver struct{}

func (codeDivergenceReportDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeDivergenceReportConn struct{ d *codeDivergenceReportDB }

func (codeDivergenceReportConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeDivergenceReportConn) Close() error { return nil }
func (codeDivergenceReportConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}

// CheckNamedValue accepts every argument as is (core binds repo
// ids and fingerprint slices).
func (codeDivergenceReportConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeDivergenceReportConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	switch {
	case strings.Contains(query, "fact_records"):
		return &codeDivergenceReportRows{}, nil
	case strings.Contains(query, "GROUP BY"):
		if strings.Contains(query, "fp_renamed") {
			return &codeDivergenceReportRows{}, nil
		}
		return &codeDivergenceReportRows{rows: [][]driver.Value{{"fp-1", int64(2), int64(420)}}}, nil
	case strings.Contains(query, "content_entities"):
		return &codeDivergenceReportRows{rows: [][]driver.Value{
			{"fp-1", "e1", "F", "function", "a/maps.go", "go", int64(210), int64(10), int64(60)},
			{"fp-1", "e2", "F", "function", "b/maps.go", "go", int64(210), int64(12), int64(62)},
		}}, nil
	case strings.Contains(query, "ingestion_scopes"):
		return &codeDivergenceReportRows{rows: [][]driver.Value{
			{"repository:r1", "my-repo", "", "", "", "my-repo", false, "repository:r1"},
		}}, nil
	default:
		return nil, errors.New("codeDivergenceReportDB: unexpected statement")
	}
}

type codeDivergenceReportRows struct {
	rows [][]driver.Value
	pos  int
}

func (r *codeDivergenceReportRows) Columns() []string {
	if len(r.rows) == 0 {
		return []string{}
	}
	cols := make([]string, len(r.rows[0]))
	return cols
}

func (r *codeDivergenceReportRows) Close() error { return nil }

func (r *codeDivergenceReportRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeDivergenceReportSpanConnector wraps inner so every query
// records one postgresql/read store span through the request
// context, the satellite span path the P-READ proof counts (core's
// own OTel spans stay core-side).
type codeDivergenceReportSpanConnector struct{ inner driver.Connector }

func (c codeDivergenceReportSpanConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &codeDivergenceReportSpanConn{inner: conn}, nil
}
func (c codeDivergenceReportSpanConnector) Driver() driver.Driver { return c.inner.Driver() }

type codeDivergenceReportSpanConn struct{ inner driver.Conn }

func (c *codeDivergenceReportSpanConn) Prepare(query string) (driver.Stmt, error) {
	return c.inner.Prepare(query)
}
func (c *codeDivergenceReportSpanConn) Close() error { return c.inner.Close() }

// Begin is the legacy driver.Conn entry: it routes through
// BeginTx, which database/sql prefers whenever both exist.
func (c *codeDivergenceReportSpanConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *codeDivergenceReportSpanConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if beginner, ok := c.inner.(driver.ConnBeginTx); ok {
		return beginner.BeginTx(ctx, opts)
	}
	// driver.Conn still requires the legacy Begin; forwarding it is
	// the only path for a connection without ConnBeginTx.
	return c.inner.Begin() //nolint:staticcheck // SA1019: legacy Begin is the required fallback here.
}

func (c *codeDivergenceReportSpanConn) CheckNamedValue(v *driver.NamedValue) error {
	if checker, ok := c.inner.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(v)
	}
	return nil
}

func (c *codeDivergenceReportSpanConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	querier, ok := c.inner.(driver.QueryerContext)
	if !ok {
		return nil, errors.New("codeDivergenceReportDB: no query context")
	}
	rows, err := querier.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "code-divergence report read"})
	return rows, nil
}

// codeDivergenceReportLaneHandler mounts the REAL coreserve
// report handler through the lane builder over db: the handler
// family the boot attaches.
func codeDivergenceReportLaneHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	handler := newCodeDivergenceReportHandler(
		db,
		coreserve.GraphBackendNeo4j,
		nil,
	)
	if handler == nil {
		t.Fatal("newCodeDivergenceReportHandler = nil, want the mounted lane")
	}
	return handler
}

// codeDivergenceReportScriptedHandler is the lane handler over a
// fresh scripted database, with the database for statement counts.
func codeDivergenceReportScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeDivergenceReportDB) {
	t.Helper()
	d := &codeDivergenceReportDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeDivergenceReportLaneHandler(t, db), d
}

// codeDivergenceReportServer builds a server with the report lane
// ON over handler, a live stub core, and a counting transport. A
// nil handler leaves the lane unconfigured.
func codeDivergenceReportServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeDivergenceReportCompute(true)
	if handler != nil {
		srv.WithCodeDivergenceReportHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeDivergenceReportReferenceAnswer is what the pinned
// coreserve report handler writes for body when mounted directly
// over the same scripted store, with core's shared principal
// injected the way the local lane injects it.
func codeDivergenceReportReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeDivergenceReportScriptedHandler(t, queryErr)
	req := codeDivergenceAuthedPost(codeDivergenceReportPath, body, accept)
	if accept == "" {
		req.Header.Del("Accept")
	}
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// serveCodeDivergenceReport sends one shared-key report POST
// through handler.
func serveCodeDivergenceReport(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := codeDivergenceAuthedPost(target, body, accept)
	if accept == "" {
		req.Header.Del("Accept")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
