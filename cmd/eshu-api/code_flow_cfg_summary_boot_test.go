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
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// bootServeCfgSummary runs one shared-key cfg-summary POST through srv.
func bootServeCfgSummary(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/cfg-summary", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// cfgCountingSource is a counting codeFlowReadSource.
type cfgCountingSource struct {
	handler http.Handler
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *cfgCountingSource) source() (http.Handler, []string, error) {
	c.calls.Add(1)
	return c.handler, c.missing, c.err
}

// cfgScriptedDB answers core's code-flow statement with zero rows.
type cfgScriptedDB struct{ queries atomic.Int32 }

func (d *cfgScriptedDB) Connect(context.Context) (driver.Conn, error) { return cfgScriptedConn{d}, nil }
func (d *cfgScriptedDB) Driver() driver.Driver                        { return cfgScriptedDriver{} }

type cfgScriptedDriver struct{}

func (cfgScriptedDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector only") }

type cfgScriptedConn struct{ d *cfgScriptedDB }

func (cfgScriptedConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (cfgScriptedConn) Close() error                             { return nil }
func (cfgScriptedConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (cfgScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c cfgScriptedConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	return cfgScriptedRows{}, nil
}

type cfgScriptedRows struct{}

func (cfgScriptedRows) Columns() []string         { return make([]string, 5) }
func (cfgScriptedRows) Close() error              { return nil }
func (cfgScriptedRows) Next([]driver.Value) error { return io.EOF }

// cfgScriptedHandler builds the production handler over a scripted
// database through core's reader.
func cfgScriptedHandler(t *testing.T) (http.Handler, *cfgScriptedDB) {
	t.Helper()
	d := &cfgScriptedDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	handler, err := buildCodeFlowCfgSummaryHandler(db)
	if err != nil {
		t.Fatalf("build handler: %v", err)
	}
	return handler, d
}

// TestApplyCodeFlowCfgSummaryComputeOffReadsOnlyTheFlag pins the
// dark default: with the flag off only the flag is read, the
// reader source is never called, and the call forwards to core.
func TestApplyCodeFlowCfgSummaryComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeFlowCfgSummaryComputeEnvVar: "", codeflowread.DSNEnv: readerDSN}}
	src := &cfgCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeFlowCfgSummaryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeFlowCfgSummaryComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeCfgSummary(srv, `{"repo_id":"r1"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeFlowCfgSummaryComputeWithMissingReaderServesCore503
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and answers core's own
// store-unavailable 503 (the nil-reader mount) without forwarding.
func TestApplyCodeFlowCfgSummaryComputeWithMissingReaderServesCore503(t *testing.T) {
	t.Parallel()

	nilHandler, err := buildCodeFlowCfgSummaryHandler(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		source codeFlowReadSource
		want   string
	}{
		"missing dsn": {(&cfgCountingSource{handler: nilHandler, missing: []string{"reader pool (" + codeflowread.DSNEnv + ")"}}).source, codeflowread.DSNEnv},
		"no source":   {nil, "no source in this build"},
		"no handler":  {(&cfgCountingSource{}).source, "source returned none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeFlowCfgSummaryCompute(srv, bootEnv(map[string]string{api.CodeFlowCfgSummaryComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeCfgSummary(srv, `{"repo_id":"repository:r1"}`)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%d %s, want a local 503, never a forward", rec.Code, rec.Body.String())
			}
			if name == "missing dsn" && !strings.Contains(rec.Body.String(), "code-flow store is unavailable") {
				t.Errorf("missing dsn body = %s, want core's own 503 bytes", rec.Body.String())
			}
		})
	}
}

// TestApplyCodeFlowCfgSummaryComputeRefusesOnSourceError pins the
// boot refusal of invalid reader configuration.
func TestApplyCodeFlowCfgSummaryComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid reader configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeFlowCfgSummaryCompute(srv, bootEnv(map[string]string{api.CodeFlowCfgSummaryComputeEnvVar: "1"}), (&cfgCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeFlowCfgSummaryComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}

// TestApplyCodeFlowCfgSummaryComputeWiresHandler pins the wired
// lane: ON with the reader answers locally through core's mount
// and never forwards.
func TestApplyCodeFlowCfgSummaryComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	handler, db := cfgScriptedHandler(t)
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeFlowCfgSummaryCompute(srv, bootEnv(map[string]string{api.CodeFlowCfgSummaryComputeEnvVar: "1"}), (&cfgCountingSource{handler: handler}).source, nil); err != nil {
		t.Fatal(err)
	}
	rec := bootServeCfgSummary(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"functions"`) || db.queries.Load() != 1 {
		t.Errorf("wired = %d %s (statements %d), want the local answer from core's reader", rec.Code, rec.Body.String(), db.queries.Load())
	}
}

// TestHandlerCodeFlowCfgSummaryOnWithoutReaderBoots pins the
// handler wiring: flag ON with no reader DSN still boots, and the
// lane answers core's 503 instead of forwarding.
func TestHandlerCodeFlowCfgSummaryOnWithoutReaderBoots(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(api.CodeFlowCfgSummaryComputeEnvVar, "true")
	t.Setenv(codeflowread.DSNEnv, "")
	t.Setenv(codeflowread.MaxConnsEnv, "")
	srv := newServer(core.URL, "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	h, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() = %v, want a boot", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/cfg-summary", strings.NewReader(`{"repo_id":"repository:r1"}`))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code-flow store is unavailable") {
		t.Errorf("%d %s, want core's local 503", rec.Code, rec.Body.String())
	}
}
