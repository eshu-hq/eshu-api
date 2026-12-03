// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence findings scripted store (satellite
// eshu-hq/eshu-api#380, epic #69): a database/sql connector that
// answers core's divergence findings statements — the phase-one
// code_function_fingerprint group-stats statement with one
// two-member exact group, and the phase-two fingerprint/content
// join with its two member rows — plus the satellite span
// connector the P-READ proof counts. It lets the lane tests drive
// the REAL coreserve reader and handler without a server. It emits
// no spans itself: span evidence comes from the span connector
// wrapping it.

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

// codeDivergenceFindingsCanonicalBody is a valid findings request
// naming a canonical repository id, the selector class the dark
// lane resolves without a catalog read. A non-canonical selector
// (repo name/slug) calls content.MatchRepositories, which the
// scripted database below answers with the one-row catalog mapping
// my-repo to repository:r1, so the name leg proves the catalog
// path without the boot's real pool.
const codeDivergenceFindingsCanonicalBody = `{"repo_id":"repository:r1","kind":"exact"}`

// codeDivergenceFindingsNameBody is the same findings request
// through the documented non-canonical selector: the repo name the
// catalog maps to repository:r1.
const codeDivergenceFindingsNameBody = `{"repo_id":"my-repo","kind":"exact"}`

// codeDivergenceFindingsDB is a database/sql connector that answers
// core's divergence findings statements: the phase-one
// code_function_fingerprint group-stats statement with one
// two-member exact group, and the phase-two fingerprint/content
// join with its two member rows. Anything else is an unexpected
// statement. It counts statements so the lane proves store reads.
type codeDivergenceFindingsDB struct {
	queries atomic.Int32
	err     error
}

func (d *codeDivergenceFindingsDB) Connect(context.Context) (driver.Conn, error) {
	return codeDivergenceFindingsConn{d}, nil
}
func (d *codeDivergenceFindingsDB) Driver() driver.Driver { return codeDivergenceFindingsDriver{} }

type codeDivergenceFindingsDriver struct{}

func (codeDivergenceFindingsDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeDivergenceFindingsConn struct{ d *codeDivergenceFindingsDB }

func (codeDivergenceFindingsConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeDivergenceFindingsConn) Close() error { return nil }
func (codeDivergenceFindingsConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}

// CheckNamedValue accepts every argument as is (core binds repo
// ids and fingerprint slices).
func (codeDivergenceFindingsConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeDivergenceFindingsConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	switch {
	case strings.Contains(query, "GROUP BY"):
		return &codeDivergenceFindingsRows{rows: [][]driver.Value{{"fp-1", int64(2), int64(420)}}}, nil
	case strings.Contains(query, "content_entities"):
		return &codeDivergenceFindingsRows{rows: [][]driver.Value{
			{"fp-1", "e1", "F", "function", "a/maps.go", "go", int64(210), int64(10), int64(60)},
			{"fp-1", "e2", "F", "function", "b/maps.go", "go", int64(210), int64(12), int64(62)},
		}}, nil
	case strings.Contains(query, "ingestion_scopes"):
		return &codeDivergenceFindingsRows{rows: [][]driver.Value{
			{"repository:r1", "my-repo", "", "", "", "my-repo", false, "repository:r1"},
		}}, nil
	default:
		return nil, errors.New("codeDivergenceFindingsDB: unexpected statement")
	}
}

type codeDivergenceFindingsRows struct {
	rows [][]driver.Value
	pos  int
}

func (r *codeDivergenceFindingsRows) Columns() []string {
	if len(r.rows) == 0 {
		return []string{}
	}
	cols := make([]string, len(r.rows[0]))
	return cols
}
func (r *codeDivergenceFindingsRows) Close() error { return nil }

func (r *codeDivergenceFindingsRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeDivergenceFindingsSpanConnector wraps inner so every query
// records one postgresql/read store span through the request
// context, the satellite span path the P-READ proof counts (core's
// own OTel spans stay core-side).
type codeDivergenceFindingsSpanConnector struct{ inner driver.Connector }

func (c codeDivergenceFindingsSpanConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &codeDivergenceFindingsSpanConn{inner: conn}, nil
}
func (c codeDivergenceFindingsSpanConnector) Driver() driver.Driver { return c.inner.Driver() }

type codeDivergenceFindingsSpanConn struct{ inner driver.Conn }

func (c *codeDivergenceFindingsSpanConn) Prepare(query string) (driver.Stmt, error) {
	return c.inner.Prepare(query)
}
func (c *codeDivergenceFindingsSpanConn) Close() error { return c.inner.Close() }

// Begin is the legacy driver.Conn entry: it routes through
// BeginTx, which database/sql prefers whenever both exist.
func (c *codeDivergenceFindingsSpanConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *codeDivergenceFindingsSpanConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if beginner, ok := c.inner.(driver.ConnBeginTx); ok {
		return beginner.BeginTx(ctx, opts)
	}
	// driver.Conn still requires the legacy Begin; forwarding it is
	// the only path for a connection without ConnBeginTx.
	return c.inner.Begin() //nolint:staticcheck // SA1019: legacy Begin is the required fallback here.
}

func (c *codeDivergenceFindingsSpanConn) CheckNamedValue(v *driver.NamedValue) error {
	if checker, ok := c.inner.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(v)
	}
	return nil
}

func (c *codeDivergenceFindingsSpanConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	querier, ok := c.inner.(driver.QueryerContext)
	if !ok {
		return nil, errors.New("codeDivergenceFindingsDB: no query context")
	}
	rows, err := querier.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "code-divergence findings read"})
	return rows, nil
}

// codeDivergenceFindingsLaneHandler mounts the REAL coreserve
// findings handler through the lane builder over db: the handler
// family the boot attaches.
func codeDivergenceFindingsLaneHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	handler, err := newCodeDivergenceFindingsHandler(
		db,
		coreserve.GraphBackendNeo4j,
		nil,
	)
	if err != nil {
		t.Fatalf("newCodeDivergenceFindingsHandler: %v", err)
	}
	return handler
}

// codeDivergenceFindingsScriptedHandler is the lane handler over a
// fresh scripted database, with the database for statement counts.
func codeDivergenceFindingsScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeDivergenceFindingsDB) {
	t.Helper()
	d := &codeDivergenceFindingsDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeDivergenceFindingsLaneHandler(t, db), d
}

// codeDivergenceFindingsServer builds a server with the findings
// lane ON over handler, a live stub core, and a counting
// transport. A nil handler leaves the lane unconfigured.
func codeDivergenceFindingsServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeDivergenceFindingsCompute(true)
	if handler != nil {
		srv.WithCodeDivergenceFindingsHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeDivergenceFindingsReferenceAnswer is what the pinned
// coreserve findings handler writes for body when mounted directly
// over the same scripted store, with core's shared principal
// injected the way the local lane injects it.
func codeDivergenceFindingsReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeDivergenceFindingsScriptedHandler(t, queryErr)
	req := codeDivergenceAuthedPost(codeDivergenceFindingsPath, body, accept)
	if accept == "" {
		req.Header.Del("Accept")
	}
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// serveCodeDivergenceFindings sends one shared-key findings POST
// through handler.
func serveCodeDivergenceFindings(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := codeDivergenceAuthedPost(target, body, accept)
	if accept == "" {
		req.Header.Del("Accept")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
