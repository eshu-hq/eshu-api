// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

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

// Dead-code lane test doubles (satellite eshu-hq/eshu-api#377).
// The lane drives the REAL coreserve dead-code mount over core's
// real content reader (coreserve.NewCodeContentReader) on a scripted
// database/sql database, the same shape the cfg-summary pilot uses:
// no fake handler bytes anywhere, so ON-vs-reference parity is
// core-vs-core. The scripted database answers the candidate-scan
// SELECT over content_entities with zero rows, so the lane answers
// the exact empty-candidates page core's own handler writes; with
// zero entities the incoming-edge probe short-circuits before
// touching Neo4j, which stays nil exactly like the pilot's
// Content/Neo4j-nil lane. err, when set, fails every statement so
// the lane proves core's own fixed-message 500 with zero core
// contact. It emits no spans: span evidence comes from the
// WrapConnector leg in the P-READ proof.

// deadCodeComputeCanonicalBody is a valid scan request: the go
// language filter with no repository selector (corpus-wide scan),
// the only shape the dark lane serves locally without a catalog.
const deadCodeComputeCanonicalBody = `{"language":"go"}`

// errDeadCodeComputeProbe fails every scripted statement: the
// injected store failure behind the lane's own-error-shape test.
var errDeadCodeComputeProbe = errors.New("dead-code compute probe store failure")

// deadCodeComputeDB is the scripted connector behind the lane's
// content reader. queries counts every statement the reader runs.
type deadCodeComputeDB struct {
	queries atomic.Int32
	err     error
}

func (d *deadCodeComputeDB) Connect(context.Context) (driver.Conn, error) {
	return deadCodeComputeConn{d}, nil
}
func (d *deadCodeComputeDB) Driver() driver.Driver { return deadCodeComputeDriver{} }

type deadCodeComputeDriver struct{}

func (deadCodeComputeDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type deadCodeComputeConn struct{ d *deadCodeComputeDB }

func (deadCodeComputeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (deadCodeComputeConn) Close() error              { return nil }
func (deadCodeComputeConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// CheckNamedValue accepts every argument as is (core binds strings,
// ints, and string slices).
func (deadCodeComputeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c deadCodeComputeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	if !strings.Contains(query, "content_entities") {
		return nil, errors.New("deadCodeComputeDB: unexpected statement")
	}
	return &deadCodeComputeRows{}, nil
}

type deadCodeComputeRows struct{}

func (r *deadCodeComputeRows) Columns() []string { return make([]string, 9) }
func (r *deadCodeComputeRows) Close() error      { return nil }

// Next answers zero rows: the empty-candidates page.
func (r *deadCodeComputeRows) Next([]driver.Value) error { return io.EOF }

// deadCodeComputeHandler mounts the real coreserve dead-code scan
// handler over db through core's own content-reader constructor:
// the exact handler the boot attaches over the opened pool.
func deadCodeComputeHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDeadCode(mux, coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeDeadCode: %v", err)
	}
	return mux
}

// deadCodeComputeScriptedHandler is deadCodeComputeHandler over a
// fresh scripted database, with the database for statement counts.
func deadCodeComputeScriptedHandler(t *testing.T, queryErr error) (http.Handler, *deadCodeComputeDB) {
	t.Helper()
	d := &deadCodeComputeDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return deadCodeComputeHandler(t, db), d
}

// deadCodeComputeServer builds a server with the dead-code lane ON
// over handler, a live stub core, and a counting transport,
// returning the production handler. A nil handler leaves the lane
// unconfigured.
func deadCodeComputeServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithDeadCodeCompute(true)
	if handler != nil {
		srv.WithDeadCodeHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// deadCodeComputeRequest builds one shared-key dead-code POST.
func deadCodeComputeRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveDeadCodeCompute sends one shared-key POST through handler.
func serveDeadCodeCompute(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, deadCodeComputeRequest(target, body, accept))
	return rec
}

// deadCodeComputeReferenceAnswer is what the pinned coreserve
// handler writes for body when mounted directly, with core's shared
// principal injected the way the local lane injects it: the
// reference bytes the lane must reproduce.
func deadCodeComputeReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := deadCodeComputeScriptedHandler(t, queryErr)
	req := deadCodeComputeRequest(deadCodeScanPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// deadCodeComputeCanonicalStatements is the statement count one
// canonical scan runs: one candidate page per go label. The ON test
// pins the count through the reference leg, never by hand.
func deadCodeComputeCanonicalStatements(t *testing.T) int {
	t.Helper()
	d := &deadCodeComputeDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	handler := deadCodeComputeHandler(t, db)
	req := deadCodeComputeRequest(deadCodeScanPath, deadCodeComputeCanonicalBody, "")
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reference canonical scan = %d %q, want 200", rec.Code, rec.Body.String())
	}
	return int(d.queries.Load())
}
