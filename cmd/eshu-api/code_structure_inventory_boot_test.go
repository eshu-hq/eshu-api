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

// bootServeStructureInventory runs one shared-key
// structure-inventory POST through srv.
func bootServeStructureInventory(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/structure/inventory", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// structureInventoryCountingSource is a counting codeStoresSource.
type structureInventoryCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *structureInventoryCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// structureInventoryScriptedDB answers core content-entities
// inventory statements with one scripted Function row and counts
// statements, mirroring the api lane tests.
type structureInventoryScriptedDB struct{ queries atomic.Int32 }

func (d *structureInventoryScriptedDB) Connect(context.Context) (driver.Conn, error) {
	return structureInventoryScriptedConn{d}, nil
}

func (d *structureInventoryScriptedDB) Driver() driver.Driver {
	return structureInventoryScriptedDriver{}
}

type structureInventoryScriptedDriver struct{}

func (structureInventoryScriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type structureInventoryScriptedConn struct{ d *structureInventoryScriptedDB }

func (structureInventoryScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (structureInventoryScriptedConn) Close() error { return nil }
func (structureInventoryScriptedConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}
func (structureInventoryScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c structureInventoryScriptedConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	switch {
	case strings.Contains(query, "function_count"):
		return &structureInventoryScriptedRows{rows: [][]driver.Value{
			{"repository:r1", "a.go", "go", int64(3)},
		}}, nil
	case strings.Contains(query, "FROM content_entities"):
		return &structureInventoryScriptedRows{rows: [][]driver.Value{{
			"e1", "repository:r1", "a.go", "Function", "F",
			int64(1), int64(10), "go", "package a",
			[]byte(`{"docstring":"does F"}`),
		}}}, nil
	default:
		return &structureInventoryScriptedRows{}, nil
	}
}

type structureInventoryScriptedRows struct {
	rows [][]driver.Value
	pos  int
}

func (r *structureInventoryScriptedRows) Columns() []string {
	if len(r.rows) == 0 {
		return []string{"id", "name", "path"}
	}
	return make([]string, len(r.rows[0]))
}
func (r *structureInventoryScriptedRows) Close() error { return nil }

func (r *structureInventoryScriptedRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// TestApplyCodeStructureInventoryComputeOffReadsOnlyTheFlag pins
// the dark default: with the flag off only the flag is read, the
// stores source is never called, and the call forwards to core.
func TestApplyCodeStructureInventoryComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeStructureInventoryComputeEnvVar: "", codecontentread.DSNEnv: readerDSN}}
	src := &structureInventoryCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeStructureInventoryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeStructureInventoryComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeStructureInventory(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeStructureInventoryComputeWithMissingStoresServesCore503
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and answers core own
// store-unavailable 503 over the nil-reader mount without
// forwarding.
func TestApplyCodeStructureInventoryComputeWithMissingStoresServesCore503(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
	}{
		"missing content pool": {(&structureInventoryCountingSource{stores: &codeStores{}, missing: []string{"content pool (" + codecontentread.DSNEnv + ")"}}).source, codecontentread.DSNEnv},
		"no source":            {nil, "no source in this build"},
		"empty stores":         {(&structureInventoryCountingSource{}).source, "source returned none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeStructureInventoryCompute(srv, bootEnv(map[string]string{api.CodeStructureInventoryComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeStructureInventory(srv, `{"repo_id":"repository:r1"}`)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%d %s, want a local 503, never a forward", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "structural inventory content index is unavailable") {
				t.Errorf("body = %s, want core own unavailable bytes", rec.Body.String())
			}
		})
	}
}

// TestApplyCodeStructureInventoryComputeRefusesOnSourceError pins
// the boot refusal of invalid stores configuration.
func TestApplyCodeStructureInventoryComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeStructureInventoryCompute(srv, bootEnv(map[string]string{api.CodeStructureInventoryComputeEnvVar: "1"}), (&structureInventoryCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeStructureInventoryComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}

// TestApplyCodeStructureInventoryComputeWiresHandler pins the wired
// lane: ON with the stores answers locally through core mount
// over the content pool and never forwards.
func TestApplyCodeStructureInventoryComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	d := &structureInventoryScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	srv := api.NewServer(core.URL, "key")
	src := &structureInventoryCountingSource{stores: &codeStores{contentDB: db}}
	if err := applyCodeStructureInventoryCompute(srv, bootEnv(map[string]string{api.CodeStructureInventoryComputeEnvVar: "1"}), src.source, nil); err != nil {
		t.Fatal(err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("source calls = %d, want the one shared build", src.calls.Load())
	}
	rec := bootServeStructureInventory(srv, `{"repo_id":"repository:r1"}`)
	if rec.Code != http.StatusOK || d.queries.Load() != 1 {
		t.Errorf("wired = %d %s (statements %d), want the local answer over one content read", rec.Code, rec.Body.String(), d.queries.Load())
	}
}

// TestBuildCodeStructureInventoryHandlerMountsInventoryRoute pins
// the lane constructor: the real mount over a nil pool answers
// core own store-unavailable 503 for the inventory route.
func TestBuildCodeStructureInventoryHandlerMountsInventoryRoute(t *testing.T) {
	t.Parallel()

	for _, stores := range []*codeStores{nil, {}} {
		handler, err := buildCodeStructureInventoryHandler(stores)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/structure/inventory", strings.NewReader(`{"repo_id":"repository:r1"}`))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "structural inventory content index is unavailable") {
			t.Errorf("nil pool = %d %q, want core own unavailable bytes", rec.Code, rec.Body.String())
		}
	}
}
