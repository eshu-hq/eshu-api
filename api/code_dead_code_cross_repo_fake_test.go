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

// Dead-code cross-repo lane test doubles (satellite
// eshu-hq/eshu-api#378). The lane drives the REAL coreserve
// cross-repo mount over core's real content reader
// (coreserve.NewCodeContentReader) on a scripted database/sql
// database: no fake handler bytes anywhere, so ON-vs-reference
// parity is core-vs-core. The scripted database answers the
// candidate-scan SELECTs over content_entities and the
// boundary-evidence SELECT over resolved_relationships with zero
// rows, so the lane answers the exact empty-buckets page core's
// own handler writes; with zero entities the incoming-edge probe
// short-circuits before touching Neo4j, which stays nil exactly
// like the scan lane's. err, when set, fails every statement so
// the lane proves core's own fixed-message error with zero core
// contact. It emits no spans: span evidence comes from the
// WrapConnector leg in the P-READ proof.

// deadCrossRepoComputeCanonicalBody is a valid cross-repo request:
// the canonical producer id (no catalog lookup) with the go
// language filter, the only producer shape the dark lane serves
// locally.
const deadCrossRepoComputeCanonicalBody = `{"repo_id":"repository:r1","language":"go"}`

// deadCrossRepoHiddenConsumerRepo is the ungranted consumer
// repository the deny non-disclosure test carries: the denied
// answer must never name it, and the denied answer must be
// byte-identical whether the store behind the lane is clean or
// failing (the deny runs zero probes either way).
const deadCrossRepoHiddenConsumerRepo = "repository:hidden-consumer"

// errDeadCrossRepoComputeProbe fails every scripted statement: the
// injected store failure behind the lane's own-error-shape test.
var errDeadCrossRepoComputeProbe = errors.New("dead-code cross-repo compute probe store failure")

// deadCrossRepoComputeDB is the scripted connector behind the
// lane's content reader. queries counts every statement the reader
// runs.
type deadCrossRepoComputeDB struct {
	queries atomic.Int32
	err     error
}

func (d *deadCrossRepoComputeDB) Connect(context.Context) (driver.Conn, error) {
	return deadCrossRepoComputeConn{d}, nil
}
func (d *deadCrossRepoComputeDB) Driver() driver.Driver { return deadCrossRepoComputeDriver{} }

type deadCrossRepoComputeDriver struct{}

func (deadCrossRepoComputeDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type deadCrossRepoComputeConn struct{ d *deadCrossRepoComputeDB }

func (deadCrossRepoComputeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (deadCrossRepoComputeConn) Close() error              { return nil }
func (deadCrossRepoComputeConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// CheckNamedValue accepts every argument as is (core binds strings,
// ints, and string slices).
func (deadCrossRepoComputeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c deadCrossRepoComputeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	// The lane issues two statement shapes: the candidate-scan
	// pages over content_entities and the repository-boundary
	// evidence read over resolved_relationships. Both answer empty
	// here, so the reference handler writes the exact
	// empty-buckets page.
	if !strings.Contains(query, "content_entities") && !strings.Contains(query, "resolved_relationships") {
		return nil, errors.New("deadCrossRepoComputeDB: unexpected statement")
	}
	return &deadCrossRepoComputeRows{}, nil
}

type deadCrossRepoComputeRows struct{}

func (r *deadCrossRepoComputeRows) Columns() []string { return make([]string, 9) }
func (r *deadCrossRepoComputeRows) Close() error      { return nil }

// Next answers zero rows: the empty-buckets page.
func (r *deadCrossRepoComputeRows) Next([]driver.Value) error { return io.EOF }

// deadCrossRepoComputeHandler mounts the real coreserve cross-repo
// handler over db through core's own content-reader constructor:
// the exact handler the boot attaches over the opened pool.
func deadCrossRepoComputeHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDeadCodeCrossRepo(mux, coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeDeadCodeCrossRepo: %v", err)
	}
	return mux
}

// deadCrossRepoComputeScriptedHandler is
// deadCrossRepoComputeHandler over a fresh scripted database, with
// the database for statement counts.
func deadCrossRepoComputeScriptedHandler(t *testing.T, queryErr error) (http.Handler, *deadCrossRepoComputeDB) {
	t.Helper()
	d := &deadCrossRepoComputeDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return deadCrossRepoComputeHandler(t, db), d
}

// deadCrossRepoComputeServer builds a server with the cross-repo
// lane ON over handler, a live stub core, and a counting
// transport, returning the production handler. A nil handler
// leaves the lane unconfigured.
func deadCrossRepoComputeServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithDeadCodeCrossRepoCompute(true)
	if handler != nil {
		srv.WithDeadCodeCrossRepoHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// deadCrossRepoComputeRequest builds one shared-key cross-repo POST.
func deadCrossRepoComputeRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveDeadCodeCrossRepoCompute sends one shared-key POST through handler.
func serveDeadCodeCrossRepoCompute(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, deadCrossRepoComputeRequest(target, body, accept))
	return rec
}

// deadCrossRepoComputeReferenceAnswer is what the pinned coreserve
// handler writes for body when mounted directly, with core's shared
// principal injected the way the local lane injects it: the
// reference bytes the lane must reproduce.
func deadCrossRepoComputeReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := deadCrossRepoComputeScriptedHandler(t, queryErr)
	req := deadCrossRepoComputeRequest(deadCodeCrossRepoPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// deadCrossRepoComputeCanonicalStatements is the statement count
// one canonical cross-repo call runs. The ON test pins the count
// through the reference leg, never by hand.
func deadCrossRepoComputeCanonicalStatements(t *testing.T) int {
	t.Helper()
	d := &deadCrossRepoComputeDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	handler := deadCrossRepoComputeHandler(t, db)
	req := deadCrossRepoComputeRequest(deadCodeCrossRepoPath, deadCrossRepoComputeCanonicalBody, "")
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reference canonical cross-repo = %d %q, want 200", rec.Code, rec.Body.String())
	}
	return int(d.queries.Load())
}
