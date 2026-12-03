// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codecontentread"
)

// bootServeSecrets runs one shared-key secrets-investigate POST
// through srv.
func bootServeSecrets(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/security/secrets/investigate", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// secretsCountingSource is a counting codeStoresSource.
type secretsCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *secretsCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// codeSecretsScriptedDB answers core's hardcoded-secret read path
// with one ready side-table row: the readiness lookup reports
// ready, the catalog lookup matches nothing, and the
// investigation read returns one finding. It counts statements.
type codeSecretsScriptedDB struct{ queries atomic.Int32 }

func (d *codeSecretsScriptedDB) Connect(context.Context) (driver.Conn, error) {
	return &codeSecretsScriptedConn{d: d}, nil
}
func (d *codeSecretsScriptedDB) Driver() driver.Driver { return codeSecretsScriptedDriver{} }

type codeSecretsScriptedDriver struct{}

func (codeSecretsScriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeSecretsScriptedConn struct{ d *codeSecretsScriptedDB }

func (codeSecretsScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeSecretsScriptedConn) Close() error { return nil }
func (c *codeSecretsScriptedConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *codeSecretsScriptedConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return codeSecretsScriptedTx{}, nil
}
func (codeSecretsScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *codeSecretsScriptedConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if strings.Contains(query, "content_file_secret_lines_state") {
		return &codeSecretsScriptedRows{cols: []string{"exists"}, rows: [][]driver.Value{{true}}}, nil
	}
	if strings.Contains(query, "FROM ingestion_scopes") {
		return &codeSecretsScriptedRows{
			cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"},
		}, nil
	}
	return &codeSecretsScriptedRows{
		cols: []string{"repo_id", "relative_path", "language", "line_number", "line_text", "finding_kind"},
		rows: [][]driver.Value{{"repository:r1", "auth/keys.go", "go", int64(7), `password = "boot-secret-value"`, "password_literal"}},
	}, nil
}

type codeSecretsScriptedTx struct{}

func (codeSecretsScriptedTx) Commit() error   { return nil }
func (codeSecretsScriptedTx) Rollback() error { return nil }

type codeSecretsScriptedRows struct {
	cols []string
	rows [][]driver.Value
	pos  int
}

func (r *codeSecretsScriptedRows) Columns() []string { return r.cols }
func (r *codeSecretsScriptedRows) Close() error      { return nil }

func (r *codeSecretsScriptedRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// secretsScriptedStores builds shared stores over a scripted
// content pool answering ready with one finding through core's
// content reader.
func secretsScriptedStores(t *testing.T) *codeStores {
	t.Helper()
	d := &codeSecretsScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return &codeStores{contentDB: db}
}

// TestApplyCodeSecretsComputeOffReadsOnlyTheFlag pins the dark
// default for #394: with the flag off only the flag is read, the
// stores source is never called, and the call forwards to core.
// The cfg-summary and taint-path flags being on must not enable
// this lane.
func TestApplyCodeSecretsComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeSecretsComputeEnvVar:        "",
		api.CodeFlowCfgSummaryComputeEnvVar: "true",
		api.CodeFlowTaintPathComputeEnvVar:  "true",
		codecontentread.DSNEnv:              readerDSN,
	}}
	src := &secretsCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSecretsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeSecretsComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeSecrets(srv, `{"repo_id":"r1"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeSecretsComputeOnServesLocally pins the ON wiring:
// the lane mount over the shared stores' scripted content pool
// (core's secrets mount over core's reader) answers
// secrets-investigate locally with one redacted finding and zero
// core hits.
func TestApplyCodeSecretsComputeOnServesLocally(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	src := &secretsCountingSource{handler: http.NewServeMux(), stores: secretsScriptedStores(t)}
	env := &recordingEnv{vars: map[string]string{api.CodeSecretsComputeEnvVar: "true"}}
	srv := api.NewServer(core.URL, "key")
	var logs bytes.Buffer
	if err := applyCodeSecretsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("source calls = %d, want the one shared-stores ask", src.calls.Load())
	}
	if !strings.Contains(logs.String(), "compute lane wired") {
		t.Errorf("ON logs = %q, want the wired line (fully-configured lane)", logs.String())
	}
	rec := bootServeSecrets(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || hits != 0 {
		t.Fatalf("ON = %d %q with core hits %d, want a local 200", rec.Code, rec.Body.String(), hits)
	}
	if !strings.Contains(rec.Body.String(), `"findings"`) || !strings.Contains(rec.Body.String(), "[REDACTED]") {
		t.Errorf("ON body = %q, want the redacted findings page", rec.Body.String())
	}
}

// TestApplyCodeSecretsComputeWithNilLogBoots pins the nil-logger
// guard: a nil log defaults to the discard handler and the
// fully-configured lane still wires and serves locally.
func TestApplyCodeSecretsComputeWithNilLogBoots(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	src := &secretsCountingSource{handler: http.NewServeMux(), stores: secretsScriptedStores(t)}
	env := &recordingEnv{vars: map[string]string{api.CodeSecretsComputeEnvVar: "true"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSecretsCompute(srv, env.get, src.source, nil); err != nil {
		t.Fatalf("ON nil-log = %v", err)
	}
	rec := bootServeSecrets(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || hits != 0 {
		t.Errorf("ON nil-log = %d %q with core hits %d, want a local 200", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeSecretsComputeWithSourcelessStoresServesLocal503
// pins the stores-nil degrade: ON with a source that returns no
// stores boots and answers the dest local 503, never a forward.
func TestApplyCodeSecretsComputeWithSourcelessStoresServesLocal503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	src := &secretsCountingSource{handler: http.NewServeMux()}
	env := &recordingEnv{vars: map[string]string{api.CodeSecretsComputeEnvVar: "1"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSecretsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON storeless = %v", err)
	}
	rec := bootServeSecrets(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code secrets compute is not configured") || hits != 0 {
		t.Errorf("storeless = %d %q core hits %d, want the dest local 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeSecretsComputeWithMissingPoolServesCore503 pins
// the half-configured lane: ON with the shared stores holding a
// nil content pool boots and answers core's own store-unavailable
// 503 over the nil-reader mount, without forwarding.
func TestApplyCodeSecretsComputeWithMissingPoolServesCore503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	src := &secretsCountingSource{stores: &codeStores{}, missing: []string{"content pool (" + codecontentread.DSNEnv + ")"}}
	env := &recordingEnv{vars: map[string]string{api.CodeSecretsComputeEnvVar: "1"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSecretsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	rec := bootServeSecrets(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "hardcoded secret investigation backend is unavailable") || hits != 0 {
		t.Errorf("missing = %d %q core hits %d, want core's permanent 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeSecretsComputeWithNoSourceServesLocal503 pins
// the base degrade posture: ON with no shared stores source
// boots and answers the dest local 503 (a nil lane handler),
// never a forward.
func TestApplyCodeSecretsComputeWithNoSourceServesLocal503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeSecretsComputeEnvVar: "1"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSecretsCompute(srv, env.get, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON sourceless = %v", err)
	}
	rec := bootServeSecrets(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code secrets compute is not configured") || hits != 0 {
		t.Errorf("sourceless = %d %q core hits %d, want the dest local 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeSecretsComputeRefusesBootError pins the refusal:
// a shared-source error refuses the boot.
func TestApplyCodeSecretsComputeRefusesBootError(t *testing.T) {
	t.Parallel()

	src := &secretsCountingSource{err: errCodeStoresSeamBoom}
	env := &recordingEnv{vars: map[string]string{api.CodeSecretsComputeEnvVar: "true"}}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeSecretsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "code secrets compute") {
		t.Fatalf("refusal = %v, want the lane-named boot refusal", err)
	}
}
