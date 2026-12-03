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

// Code-symbol-search compute boot pins (satellite
// eshu-hq/eshu-api#396): the flag-gated wiring of the symbol-search
// dark lane over the shared code-stores runtime, mirroring the
// code-flow taint-path boot shape
// (cmd/eshu-api/code_flow_taint_path_boot_test.go) and the cypher
// lane (cmd/eshu-api/code_cypher_boot_test.go, the same stores
// source). OFF never calls the stores source; ON wires the
// boot-built handler over the scripted content pool (the boot
// evaluates the optional hybrid ranker from the environment — nil
// without semantic-search config — and threads it into the lane
// handler); a source error refuses the boot; missing or unopened
// pieces degrade to the dest local 503 with the boot continuing.

// codeSymbolSearchCountingSource is a counting codeStoresSource.
type codeSymbolSearchCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *codeSymbolSearchCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// bootServeSymbolSearch runs one shared-key symbol-search POST
// through srv.
func bootServeSymbolSearch(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/symbols/search", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// symbolSearchBootDB is a database/sql connector answering core's
// symbol-aware content statement with one renderApp row, so the ON
// test drives the production lane handler — the exact handler the
// boot attaches — without a server. The row mirrors the api lane
// fake (api/code_symbol_search_compute_fake_test.go): the reference
// answer is a non-empty lexical page, asserted here, not invented.
type symbolSearchBootDB struct{ queries atomic.Int32 }

func (d *symbolSearchBootDB) Connect(context.Context) (driver.Conn, error) {
	return symbolSearchBootConn{d}, nil
}
func (d *symbolSearchBootDB) Driver() driver.Driver { return symbolSearchBootDriver{} }

type symbolSearchBootDriver struct{}

func (symbolSearchBootDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type symbolSearchBootConn struct{ d *symbolSearchBootDB }

func (symbolSearchBootConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (symbolSearchBootConn) Close() error                             { return nil }
func (symbolSearchBootConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (symbolSearchBootConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c symbolSearchBootConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if !strings.Contains(query, "content_entities") {
		return nil, errors.New("symbolSearchBootDB: unexpected statement")
	}
	return &symbolSearchBootRows{}, nil
}

// symbolSearchBootRows is the single renderApp entity the
// symbol-aware SearchSymbols leg returns.
type symbolSearchBootRows struct{ done bool }

func (r *symbolSearchBootRows) Columns() []string {
	return []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata"}
}
func (r *symbolSearchBootRows) Close() error { return nil }
func (r *symbolSearchBootRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(dest, []driver.Value{"entity-render", "repository:r1", "ui/render.go", "function", "renderApp", int64(1), int64(5), "go", "func renderApp() { render the app }", nil})
	return nil
}

// symbolSearchBootStores opens a scripted content pool and returns
// the shared stores over it: what a healthy boot hands the lane
// builder.
func symbolSearchBootStores(t *testing.T) (*codeStores, *symbolSearchBootDB) {
	t.Helper()
	d := &symbolSearchBootDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return &codeStores{contentDB: db}, d
}

// TestApplyCodeSymbolSearchComputeOffReadsOnlyTheFlag pins the dark
// default for #396: with the flag off only the flag is read, the
// stores source is never called, and the call forwards to core. A
// sibling lane flag being on must not enable this lane.
func TestApplyCodeSymbolSearchComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeSymbolSearchComputeEnvVar:  "",
		api.CodeFlowTaintPathComputeEnvVar: "true",
		codecontentread.DSNEnv:             readerDSN,
	}}
	src := &codeSymbolSearchCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSymbolSearchCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeSymbolSearchComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeSymbolSearch(srv, `{"symbol":"renderApp","repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeSymbolSearchComputeOnWiresHandler pins the ON
// wiring: the boot-built handler over the scripted content pool
// answers the canonical symbol query locally with the renderApp
// page — a 503 would mean the lane stayed unconfigured — with zero
// core contact.
func TestApplyCodeSymbolSearchComputeOnWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	stores, db := symbolSearchBootStores(t)
	src := &codeSymbolSearchCountingSource{handler: http.NewServeMux(), stores: stores}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSymbolSearchCompute(srv, bootEnv(map[string]string{api.CodeSymbolSearchComputeEnvVar: "true"}), src.source, nil); err != nil {
		t.Fatalf("ON = %v", err)
	}
	if src.calls.Load() == 0 {
		t.Fatal("ON never called the stores source, want the shared stores read")
	}
	rec := bootServeSymbolSearch(srv, `{"symbol":"renderApp","repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "renderApp") {
		t.Fatalf("ON wired = %d %q, want the local 200 naming renderApp", rec.Code, rec.Body.String())
	}
	if db.queries.Load() == 0 {
		t.Error("ON wired: no content statements ran, want the symbol-aware leg")
	}
}

// TestApplyCodeSymbolSearchComputeWithMissingPiecesDegradesToLocal503
// pins the half-configured lane: ON with a missing piece, no
// stores, or a source that returned nothing still boots, logs one
// error naming the pieces, and answers the dest local 503 naming
// the symbol-search lane — never a forward.
func TestApplyCodeSymbolSearchComputeWithMissingPiecesDegradesToLocal503(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
	}{
		"nil pool":             {(&codeSymbolSearchCountingSource{handler: mux, stores: &codeStores{}, missing: []string{"content pool (" + codecontentread.DSNEnv + ")"}}).source, codecontentread.DSNEnv},
		"unopened pool":        {(&codeSymbolSearchCountingSource{handler: mux, stores: &codeStores{}}).source, "code stores content pool (unopened)"},
		"no stores":            {(&codeSymbolSearchCountingSource{handler: mux}).source, "code stores (source returned none)"},
		"source returned none": {(&codeSymbolSearchCountingSource{stores: &codeStores{}}).source, "code stores (source returned none)"},
		"no source in build":   {nil, "code stores (no source in this build)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeSymbolSearchCompute(srv, bootEnv(map[string]string{api.CodeSymbolSearchComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeSymbolSearch(srv, `{"symbol":"renderApp","repo_id":"repository:r1"}`)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%d %s, want the dest local 503, never a forward", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "code symbol-search compute is not configured") {
				t.Errorf("degrade body = %q, want the symbol-search unconfigured message", rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("degrade carries Retry-After %q, want the permanent 503", rec.Header().Get("Retry-After"))
			}
		})
	}
}

// TestApplyCodeSymbolSearchComputeRefusesOnSourceError pins the
// boot refusal of invalid shared-stores configuration.
func TestApplyCodeSymbolSearchComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid shared stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeSymbolSearchCompute(srv, bootEnv(map[string]string{api.CodeSymbolSearchComputeEnvVar: "1"}), (&codeSymbolSearchCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeSymbolSearchComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}
