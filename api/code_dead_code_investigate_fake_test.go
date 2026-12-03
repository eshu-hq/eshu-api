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

// Dead-code investigate lane test doubles (satellite
// eshu-hq/eshu-api#379). The lane drives the REAL coreserve
// investigate mount over core's real content reader
// (coreserve.NewCodeContentReader) on a scripted database/sql
// database, the same shape the scan lane (#377) uses: no fake
// handler bytes anywhere, so ON-vs-reference parity is core-vs-core.
// The scripted database answers every candidate-scan SELECT over
// content_entities with zero rows, so the reference handler answers
// exactly what core's own handler writes for the empty corpus —
// pinned by byte parity in the lane tests (plus that shape), never
// an invented body. With zero entities the incoming-edge probe
// short-circuits before touching Neo4j, which stays nil exactly
// like the scan lane's Content/Neo4j-nil lane. err, when set, fails
// every statement so the lane proves core's own fixed-message error
// with zero core contact. It emits no spans: span evidence comes
// from the WrapConnector leg in the P-READ proof.

// deadCodeInvestigateComputeCanonicalBody is a valid investigate
// request: the go language filter with no repository selector
// (corpus-wide investigate), the only shape the dark lane serves
// locally without a catalog.
const deadCodeInvestigateComputeCanonicalBody = `{"language":"go"}`

// errDeadCodeInvestigateComputeProbe fails every scripted
// statement: the injected store failure behind the lane's
// own-error-shape test.
var errDeadCodeInvestigateComputeProbe = errors.New("dead-code investigate compute probe store failure")

// deadCodeInvestigateComputeDB is the scripted connector behind
// the lane's content reader. queries counts every statement the
// reader runs.
type deadCodeInvestigateComputeDB struct {
	queries atomic.Int32
	err     error
}

func (d *deadCodeInvestigateComputeDB) Connect(context.Context) (driver.Conn, error) {
	return deadCodeInvestigateComputeConn{d}, nil
}

func (d *deadCodeInvestigateComputeDB) Driver() driver.Driver {
	return deadCodeInvestigateComputeDriver{}
}

type deadCodeInvestigateComputeDriver struct{}

func (deadCodeInvestigateComputeDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type deadCodeInvestigateComputeConn struct{ d *deadCodeInvestigateComputeDB }

func (deadCodeInvestigateComputeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (deadCodeInvestigateComputeConn) Close() error { return nil }
func (deadCodeInvestigateComputeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}

// CheckNamedValue accepts every argument as is (core binds strings,
// ints, and string slices).
func (deadCodeInvestigateComputeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c deadCodeInvestigateComputeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	if !strings.Contains(query, "content_entities") {
		return nil, errors.New("deadCodeInvestigateComputeDB: unexpected statement")
	}
	return &deadCodeInvestigateComputeRows{}, nil
}

type deadCodeInvestigateComputeRows struct{}

func (r *deadCodeInvestigateComputeRows) Columns() []string { return make([]string, 9) }
func (r *deadCodeInvestigateComputeRows) Close() error      { return nil }

// Next answers zero rows: the empty-corpus page.
func (r *deadCodeInvestigateComputeRows) Next([]driver.Value) error { return io.EOF }

// deadCodeInvestigateComputeHandler mounts the real coreserve
// investigate handler over db through core's own content-reader
// constructor: the exact handler the boot attaches over the opened
// pool.
func deadCodeInvestigateComputeHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDeadCodeInvestigate(mux, coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeDeadCodeInvestigate: %v", err)
	}
	return mux
}

// deadCodeInvestigateComputeScriptedHandler is
// deadCodeInvestigateComputeHandler over a fresh scripted database,
// with the database for statement counts.
func deadCodeInvestigateComputeScriptedHandler(t *testing.T, queryErr error) (http.Handler, *deadCodeInvestigateComputeDB) {
	t.Helper()
	d := &deadCodeInvestigateComputeDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return deadCodeInvestigateComputeHandler(t, db), d
}

// deadCodeInvestigateComputeServer builds a server with the
// investigate lane ON over handler, a live stub core, and a
// counting transport, returning the production handler. A nil
// handler leaves the lane unconfigured.
func deadCodeInvestigateComputeServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithDeadCodeInvestigateCompute(true)
	if handler != nil {
		srv.WithDeadCodeInvestigateHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// deadCodeInvestigateComputeRequest builds one shared-key
// investigate POST.
func deadCodeInvestigateComputeRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveDeadCodeInvestigateCompute sends one shared-key POST through
// handler.
func serveDeadCodeInvestigateCompute(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, deadCodeInvestigateComputeRequest(target, body, accept))
	return rec
}

// deadCodeInvestigateComputeReferenceAnswer is what the pinned
// coreserve handler writes for body when mounted directly, with
// core's shared principal injected the way the local lane injects
// it: the reference bytes the lane must reproduce.
func deadCodeInvestigateComputeReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := deadCodeInvestigateComputeScriptedHandler(t, queryErr)
	req := deadCodeInvestigateComputeRequest(deadCodeInvestigatePath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// deadCodeInvestigateComputeCanonicalStatements is the statement
// count one canonical investigate runs. The ON test pins the count
// through the reference leg, never by hand.
func deadCodeInvestigateComputeCanonicalStatements(t *testing.T) int {
	t.Helper()
	d := &deadCodeInvestigateComputeDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	handler := deadCodeInvestigateComputeHandler(t, db)
	req := deadCodeInvestigateComputeRequest(deadCodeInvestigatePath, deadCodeInvestigateComputeCanonicalBody, "")
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reference canonical investigate = %d %q, want 200", rec.Code, rec.Body.String())
	}
	return int(d.queries.Load())
}
