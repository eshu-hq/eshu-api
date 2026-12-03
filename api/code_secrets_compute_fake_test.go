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

// codeSecretsCanonicalBody is a valid secrets-investigate request
// naming a canonical repository id, the only selector class the
// dark lane resolves (Neo4j is nil in the lane deps).
const codeSecretsCanonicalBody = `{"repo_id":"repository:r1"}`

// codeSecretsParityBody is the OFF-lane relay body. It names a
// non-canonical selector, which the ON lane answers with core's
// selector 400.
const codeSecretsParityBody = `{"repo_id":"r1"}`

// codeSecretsRow is one scripted hardcoded-secret finding row the
// fake database answers, in the side-table column order the
// content reader scans (repo_id, relative_path, language,
// line_number, line_text, finding_kind).
type codeSecretsRow struct {
	repoID       string
	relativePath string
	language     string
	lineNumber   int64
	lineText     string
	findingKind  string
}

// codeSecretsVisibleRow is the default scripted finding: a
// password literal whose raw value the response must never carry
// (the lane answers the redacted excerpt only).
var codeSecretsVisibleRow = codeSecretsRow{
	repoID:       "repository:r1",
	relativePath: "auth/keys.go",
	language:     "go",
	lineNumber:   7,
	lineText:     `password = "hunter2-secret-value"`,
	findingKind:  "password_literal",
}

// codeSecretsRawValue is the secret literal the scripted row
// carries. No lane answer may contain it: the handler redacts it
// to [REDACTED] before writing.
const codeSecretsRawValue = "hunter2-secret-value"

// codeSecretsDB is a database/sql connector that answers core's
// hardcoded-secret read path: the side-table readiness lookup,
// then the investigation rows. The ready flag selects the
// readiness answer (side table when true, legacy scan when
// false); the investigation query always answers rows, the same
// rows on both paths. err, when set, fails every statement. The
// lane tests drive the REAL coreserve content reader and handler
// over it. It emits no spans: span evidence comes from
// internal/codecontentread in the P-READ proof.
type codeSecretsDB struct {
	queries atomic.Int32
	ready   bool
	rows    []codeSecretsRow
	err     error
}

func (d *codeSecretsDB) Connect(context.Context) (driver.Conn, error) {
	return &codeSecretsConn{d: d}, nil
}
func (d *codeSecretsDB) Driver() driver.Driver { return codeSecretsDriver{} }

type codeSecretsDriver struct{}

func (codeSecretsDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeSecretsConn struct{ d *codeSecretsDB }

func (codeSecretsConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeSecretsConn) Close() error { return nil }
func (c *codeSecretsConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *codeSecretsConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return codeSecretsTx{}, nil
}

// CheckNamedValue accepts every argument as is (core binds
// repository id lists).
func (codeSecretsConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *codeSecretsConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	if strings.Contains(query, "content_file_secret_lines_state") {
		return &codeSecretsRows{cols: []string{"exists"}, rows: [][]driver.Value{{c.d.ready}}}, nil
	}
	if strings.Contains(query, "FROM ingestion_scopes") {
		// The repository-catalog lookup core's selector runs for
		// non-canonical selectors: the scripted store holds no
		// repository but the canonical one, so it matches nothing
		// and the lane answers core's selector 400.
		return &codeSecretsRows{
			cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"},
		}, nil
	}
	values := make([][]driver.Value, 0, len(c.d.rows))
	for _, row := range c.d.rows {
		values = append(values, []driver.Value{row.repoID, row.relativePath, row.language, row.lineNumber, row.lineText, row.findingKind})
	}
	return &codeSecretsRows{
		cols: []string{"repo_id", "relative_path", "language", "line_number", "line_text", "finding_kind"},
		rows: values,
	}, nil
}

type codeSecretsTx struct{}

func (codeSecretsTx) Commit() error   { return nil }
func (codeSecretsTx) Rollback() error { return nil }

type codeSecretsRows struct {
	cols []string
	rows [][]driver.Value
	pos  int
}

func (r *codeSecretsRows) Columns() []string { return r.cols }
func (r *codeSecretsRows) Close() error      { return nil }

func (r *codeSecretsRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeSecretsHandler mounts the real coreserve secrets handler
// over db through core's own content reader constructor: the
// exact handler the boot attaches
// (cmd/eshu-api/code_secrets_boot.go).
func codeSecretsHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeHardcodedSecrets(mux, coreserve.CodeHardcodedSecretsDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeHardcodedSecrets: %v", err)
	}
	return mux
}

// codeSecretsScriptedHandler is codeSecretsHandler over a fresh
// scripted database with the readiness the lane expects and the
// database for statement counts.
func codeSecretsScriptedHandler(t *testing.T, ready bool, rows []codeSecretsRow, queryErr error) (http.Handler, *codeSecretsDB) {
	t.Helper()
	d := &codeSecretsDB{ready: ready, rows: rows, err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeSecretsHandler(t, db), d
}

// codeSecretsServer builds a server with the lane ON over handler,
// a live stub core, and a counting transport, returning the
// production handler. A nil handler leaves the lane unconfigured.
func codeSecretsServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeSecretsCompute(true)
	if handler != nil {
		srv.WithCodeSecretsHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeSecretsRequest builds one shared-key POST.
func codeSecretsRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveCodeSecrets sends one shared-key POST through handler.
func serveCodeSecrets(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, codeSecretsRequest(target, body, accept))
	return rec
}

// codeSecretsReferenceAnswer is what the pinned coreserve handler
// writes for body when mounted directly, with core's shared
// principal injected the way the local lane injects it: the
// reference bytes the lane must reproduce.
func codeSecretsReferenceAnswer(t *testing.T, body, accept string, ready bool, rows []codeSecretsRow, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeSecretsScriptedHandler(t, ready, rows, queryErr)
	req := codeSecretsRequest(codeSecretsPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
