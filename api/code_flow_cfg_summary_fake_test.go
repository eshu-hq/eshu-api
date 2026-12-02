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
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// codeFlowCfgCanonicalBody is a valid cfg-summary request naming a
// canonical repository id, the only selector class the dark pilot
// resolves (Neo4j/Content nil; docs/decisions/code-flow-census.md).
const codeFlowCfgCanonicalBody = `{"repo_id":"repository:r1"}`

// codeFlowCfgDB is a database/sql connector that answers core's
// cumulative active code-flow statement with one
// code_dataflow_function row and counts statements. It lets the
// lane tests drive the REAL coreserve reader and handler without a
// server (the collector readerProofDB precedent). It emits no
// spans: span evidence comes from internal/codeflowread in the
// P-READ proof. err, when set, fails every statement.
type codeFlowCfgDB struct {
	queries atomic.Int32
	err     error
}

func (d *codeFlowCfgDB) Connect(context.Context) (driver.Conn, error) {
	return codeFlowCfgConn{d}, nil
}
func (d *codeFlowCfgDB) Driver() driver.Driver { return codeFlowCfgDriver{} }

type codeFlowCfgDriver struct{}

func (codeFlowCfgDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeFlowCfgConn struct{ d *codeFlowCfgDB }

func (codeFlowCfgConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeFlowCfgConn) Close() error              { return nil }
func (codeFlowCfgConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// CheckNamedValue accepts every argument as is (core binds a []string).
func (codeFlowCfgConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeFlowCfgConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	if !strings.Contains(query, "fact_records") {
		return nil, errors.New("codeFlowCfgDB: unexpected statement")
	}
	at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	payload := []byte(`{"repo_id":"repository:r1","relative_path":"a.go","function_name":"F","language":"go","line_number":1,"cfg_blocks":[{"id":"b1"}],"cfg_edges":[]}`)
	return &codeFlowCfgRows{cols: 5, rows: [][]driver.Value{{"f1", "g1", "code_dataflow_function", at, payload}}}, nil
}

type codeFlowCfgRows struct {
	cols int
	rows [][]driver.Value
	pos  int
}

func (r *codeFlowCfgRows) Columns() []string { return make([]string, r.cols) }
func (r *codeFlowCfgRows) Close() error      { return nil }

func (r *codeFlowCfgRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeFlowCfgHandler mounts the real coreserve cfg-summary handler
// over db through core's own reader constructor: the exact handler
// the boot attaches (cmd/eshu-api/code_flow_reader_boot.go).
func codeFlowCfgHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeFlowCfgSummary(mux, coreserve.CodeFlowCfgSummaryDeps{
		CodeFlow: coreserve.NewCodeFlowReader(db),
	}); err != nil {
		t.Fatalf("MountCodeFlowCfgSummary: %v", err)
	}
	return mux
}

// codeFlowCfgScriptedHandler is codeFlowCfgHandler over a fresh
// scripted database, with the database for statement counts.
func codeFlowCfgScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeFlowCfgDB) {
	t.Helper()
	d := &codeFlowCfgDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeFlowCfgHandler(t, db), d
}

// codeFlowCfgServer builds a server with the lane ON over handler, a
// live stub core, and a counting transport, returning the production
// handler. A nil handler leaves the lane unconfigured.
func codeFlowCfgServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeFlowCfgSummaryCompute(true)
	if handler != nil {
		srv.WithCodeFlowCfgSummaryHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeFlowCfgRequest builds one shared-key POST.
func codeFlowCfgRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveCodeFlowCfg sends one shared-key POST through handler.
func serveCodeFlowCfg(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, codeFlowCfgRequest(target, body, accept))
	return rec
}

// codeFlowCfgReferenceAnswer is what the pinned coreserve handler
// writes for body when mounted directly, with core's shared
// principal injected the way the local lane injects it: the
// reference bytes the lane must reproduce.
func codeFlowCfgReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeFlowCfgScriptedHandler(t, queryErr)
	req := codeFlowCfgRequest(codeFlowCfgSummaryPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
