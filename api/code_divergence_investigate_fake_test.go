// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence investigate scripted store (satellite
// eshu-hq/eshu-api#381, epic #69): a database/sql connector that
// answers core's divergence investigate statements — the
// code_function_fingerprint/content_entities members join for one
// addressed exact fingerprint — plus the satellite span connector
// the P-READ proof counts. It lets the lane tests drive the REAL
// coreserve investigate mount and handler without a server. It
// emits no spans itself: span evidence comes from the span
// connector wrapping it.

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

// codeDivergenceInvestigateCanonicalBody is a valid investigate
// request naming a canonical repository id, the selector class the
// dark lane resolves without a catalog read, plus the exact kind
// and fingerprint the scripted store answers. A non-canonical
// selector (repo name/slug) calls content.MatchRepositories, which
// the scripted database below answers with the one-row catalog
// mapping my-repo to repository:r1, so the name leg proves the
// catalog path without the boot's real pool.
const codeDivergenceInvestigateCanonicalBody = `{"repo_id":"repository:r1","kind":"exact","fingerprint":"fp-1"}`

// codeDivergenceInvestigateNameBody is the same investigate request
// through the documented non-canonical selector: the repo name the
// catalog maps to repository:r1.
const codeDivergenceInvestigateNameBody = `{"repo_id":"my-repo","kind":"exact","fingerprint":"fp-1"}`

// codeDivergenceInvestigateDB is a database/sql connector that
// answers core's divergence investigate members statement: the
// fingerprint/content join with two member rows for fp-1.
// Anything else is an unexpected statement. It counts statements
// so the lane proves store reads.
type codeDivergenceInvestigateDB struct {
	queries atomic.Int32
	err     error
}

func (d *codeDivergenceInvestigateDB) Connect(context.Context) (driver.Conn, error) {
	return codeDivergenceInvestigateConn{d}, nil
}

func (d *codeDivergenceInvestigateDB) Driver() driver.Driver {
	return codeDivergenceInvestigateDriver{}
}

type codeDivergenceInvestigateDriver struct{}

func (codeDivergenceInvestigateDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeDivergenceInvestigateConn struct{ d *codeDivergenceInvestigateDB }

func (codeDivergenceInvestigateConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeDivergenceInvestigateConn) Close() error { return nil }
func (codeDivergenceInvestigateConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}

// CheckNamedValue accepts every argument as is (core binds repo
// ids and fingerprint slices).
func (codeDivergenceInvestigateConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeDivergenceInvestigateConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	switch {
	case strings.Contains(query, "content_entities"):
		return &codeDivergenceInvestigateRows{rows: [][]driver.Value{
			{"fp-1", "e1", "F", "function", "a/maps.go", "go", int64(210), int64(10), int64(60)},
			{"fp-1", "e2", "F", "function", "b/maps.go", "go", int64(210), int64(12), int64(62)},
		}}, nil
	case strings.Contains(query, "ingestion_scopes"):
		return &codeDivergenceInvestigateRows{rows: [][]driver.Value{
			{"repository:r1", "my-repo", "", "", "", "my-repo", false, "repository:r1"},
		}}, nil
	default:
		return nil, errors.New("codeDivergenceInvestigateDB: unexpected statement")
	}
}

type codeDivergenceInvestigateRows struct {
	rows [][]driver.Value
	pos  int
}

func (r *codeDivergenceInvestigateRows) Columns() []string {
	if len(r.rows) == 0 {
		return []string{}
	}
	cols := make([]string, len(r.rows[0]))
	return cols
}
func (r *codeDivergenceInvestigateRows) Close() error { return nil }

func (r *codeDivergenceInvestigateRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeDivergenceInvestigateSpanConnector wraps inner so every
// query records one postgresql/read store span through the request
// context, the satellite span path the P-READ proof counts (core's
// own OTel spans stay core-side).
type codeDivergenceInvestigateSpanConnector struct{ inner driver.Connector }

func (c codeDivergenceInvestigateSpanConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &codeDivergenceInvestigateSpanConn{inner: conn}, nil
}
func (c codeDivergenceInvestigateSpanConnector) Driver() driver.Driver { return c.inner.Driver() }

type codeDivergenceInvestigateSpanConn struct{ inner driver.Conn }

func (c *codeDivergenceInvestigateSpanConn) Prepare(query string) (driver.Stmt, error) {
	return c.inner.Prepare(query)
}
func (c *codeDivergenceInvestigateSpanConn) Close() error { return c.inner.Close() }

// Begin is the legacy driver.Conn entry: it routes through
// BeginTx, which database/sql prefers whenever both exist.
func (c *codeDivergenceInvestigateSpanConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *codeDivergenceInvestigateSpanConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if beginner, ok := c.inner.(driver.ConnBeginTx); ok {
		return beginner.BeginTx(ctx, opts)
	}
	// driver.Conn still requires the legacy Begin; forwarding it is
	// the only path for a connection without ConnBeginTx.
	return c.inner.Begin() //nolint:staticcheck // SA1019: legacy Begin is the required fallback here.
}

func (c *codeDivergenceInvestigateSpanConn) CheckNamedValue(v *driver.NamedValue) error {
	if checker, ok := c.inner.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(v)
	}
	return nil
}

func (c *codeDivergenceInvestigateSpanConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	querier, ok := c.inner.(driver.QueryerContext)
	if !ok {
		return nil, errors.New("codeDivergenceInvestigateDB: no query context")
	}
	rows, err := querier.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Name: "code-divergence investigate read"})
	return rows, nil
}

// codeDivergenceInvestigateLaneHandler mounts the REAL coreserve
// investigate handler through the lane builder over db: the
// handler family the boot attaches.
func codeDivergenceInvestigateLaneHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	handler, err := newCodeDivergenceInvestigateHandler(
		db,
		coreserve.GraphBackendNeo4j,
		nil,
	)
	if err != nil {
		t.Fatalf("newCodeDivergenceInvestigateHandler: %v", err)
	}
	return handler
}

// codeDivergenceInvestigateScriptedHandler is the lane handler
// over a fresh scripted database, with the database for statement
// counts.
func codeDivergenceInvestigateScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeDivergenceInvestigateDB) {
	t.Helper()
	d := &codeDivergenceInvestigateDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeDivergenceInvestigateLaneHandler(t, db), d
}

// codeDivergenceInvestigateServer builds a server with the
// investigate lane ON over handler, a live stub core, and a
// counting transport. A nil handler leaves the lane
// unconfigured.
func codeDivergenceInvestigateServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeDivergenceInvestigateCompute(true)
	if handler != nil {
		srv.WithCodeDivergenceInvestigateHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeDivergenceInvestigateReferenceAnswer is what the pinned
// coreserve investigate handler writes for body when mounted
// directly over the same scripted store, with core's shared
// principal injected the way the local lane injects it.
func codeDivergenceInvestigateReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeDivergenceInvestigateScriptedHandler(t, queryErr)
	req := codeDivergenceAuthedPost(codeDivergenceInvestigatePath, body, accept)
	if accept == "" {
		req.Header.Del("Accept")
	}
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// serveCodeDivergenceInvestigate sends one shared-key investigate
// POST through handler.
func serveCodeDivergenceInvestigate(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := codeDivergenceAuthedPost(target, body, accept)
	if accept == "" {
		req.Header.Del("Accept")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
