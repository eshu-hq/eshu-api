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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// bootServeDeadCodeCrossRepo runs one shared-key dead-code
// cross-repo POST through srv.
func bootServeDeadCodeCrossRepo(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/dead-code/cross-repo", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// deadCrossRepoCountingSource is a counting codeStoresSource. A nil
// handler with empty missing would break the source contract (the
// production runtime never returns it); legs that need the wired
// path set handler to an empty shared mux.
type deadCrossRepoCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *deadCrossRepoCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// deadCrossRepoScriptedDB answers every content statement with zero
// rows: the empty-buckets page.
type deadCrossRepoScriptedDB struct{ queries atomic.Int32 }

func (d *deadCrossRepoScriptedDB) Connect(context.Context) (driver.Conn, error) {
	return deadCrossRepoScriptedConn{d}, nil
}

func (d *deadCrossRepoScriptedDB) Driver() driver.Driver {
	return deadCrossRepoScriptedDriver{}
}

type deadCrossRepoScriptedDriver struct{}

func (deadCrossRepoScriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type deadCrossRepoScriptedConn struct{ d *deadCrossRepoScriptedDB }

func (deadCrossRepoScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (deadCrossRepoScriptedConn) Close() error { return nil }
func (deadCrossRepoScriptedConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}
func (deadCrossRepoScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c deadCrossRepoScriptedConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	return deadCrossRepoScriptedRows{}, nil
}

type deadCrossRepoScriptedRows struct{}

func (deadCrossRepoScriptedRows) Columns() []string         { return make([]string, 9) }
func (deadCrossRepoScriptedRows) Close() error              { return nil }
func (deadCrossRepoScriptedRows) Next([]driver.Value) error { return io.EOF }

// deadCrossRepoScriptedStores opens a scripted content pool with no
// graph: the canonical cross-repo request resolves corpus-wide
// without a catalog.
func deadCrossRepoScriptedStores(t *testing.T) (*codeStores, *deadCrossRepoScriptedDB) {
	t.Helper()
	d := &deadCrossRepoScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return &codeStores{contentDB: db}, d
}

// TestApplyCodeDeadCodeCrossRepoComputeOffReadsOnlyTheFlag pins the
// dark default: with the flag off only the flag is read, the stores
// source is never called, and the call forwards to core.
func TestApplyCodeDeadCodeCrossRepoComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.DeadCodeCrossRepoComputeEnvVar: ""}}
	src := &deadCrossRepoCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeDeadCodeCrossRepoCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.DeadCodeCrossRepoComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeDeadCodeCrossRepo(srv, `{"repo_id":"repository:r1","language":"go"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeDeadCodeCrossRepoComputeWithMissingStoresServesLocal503
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and answers the local 503 over
// the unconfigured lane without forwarding.
func TestApplyCodeDeadCodeCrossRepoComputeWithMissingStoresServesLocal503(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
	}{
		"missing pieces": {(&deadCrossRepoCountingSource{stores: &codeStores{}, missing: []string{"content pool (ESHU_CODE_CONTENT_DSN)"}}).source, "content pool"},
		"no source":      {nil, "no source in this build"},
		"no handler":     {(&deadCrossRepoCountingSource{}).source, "source returned none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeDeadCodeCrossRepoCompute(srv, bootEnv(map[string]string{api.DeadCodeCrossRepoComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeDeadCodeCrossRepo(srv, `{"repo_id":"repository:r1","language":"go"}`)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "dead-code cross-repo compute is not configured") {
				t.Errorf("%d %s, want the lane's unconfigured 503, never a forward", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestApplyCodeDeadCodeCrossRepoComputeWithNilContentPoolDegradesToLocal503
// pins the nil-pool guard: ON with stores present but no content
// pool boots, logs one error naming the pool, and answers the
// lane's unconfigured 503 — never a forward, never a mount over
// the nil pool (core's cross-repo handler would dereference it).
func TestApplyCodeDeadCodeCrossRepoComputeWithNilContentPoolDegradesToLocal503(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	src := (&deadCrossRepoCountingSource{handler: http.NewServeMux(), stores: &codeStores{}}).source
	if err := applyCodeDeadCodeCrossRepoCompute(srv, bootEnv(map[string]string{api.DeadCodeCrossRepoComputeEnvVar: "true"}), src, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), "content pool") {
		t.Errorf("logs = %s, want one error naming the content pool", logs.String())
	}
	rec := bootServeDeadCodeCrossRepo(srv, `{"repo_id":"repository:r1","language":"go"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "dead-code cross-repo compute is not configured") {
		t.Errorf("%d %s, want the lane's unconfigured 503, never a forward", rec.Code, rec.Body.String())
	}
}

// TestBuildCodeDeadCodeCrossRepoHandlerReturnsNilWithoutContentPool
// pins the build guard directly: a nil stores handle or a stores
// handle with no content pool yields nil, never a mount (core's
// cross-repo handler would dereference the nil pool).
func TestBuildCodeDeadCodeCrossRepoHandlerReturnsNilWithoutContentPool(t *testing.T) {
	t.Parallel()

	for name, stores := range map[string]*codeStores{
		"nil stores":       nil,
		"nil content pool": {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if handler := buildCodeDeadCodeCrossRepoHandler(stores); handler != nil {
				t.Errorf("handler = %v, want nil without a content pool", handler)
			}
		})
	}
}

// TestMountCodeDeadCodeCrossRepoNilMuxContract pins the
// pinned-coreserve (v0.8.0) mount error contract the cross-repo
// build relies on when discarding the mount error:
// MountCodeDeadCodeCrossRepo fails only on a nil mux ("A nil mux
// is an error and registers nothing") and mounts over the exact
// nil-tolerated deps shape the build passes. A future library
// dep-validation error fails here at bump time instead of silently
// serving an empty mux in production.
func TestMountCodeDeadCodeCrossRepoNilMuxContract(t *testing.T) {
	t.Parallel()

	deps := coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(nil, nil),
	}
	if err := coreserve.MountCodeDeadCodeCrossRepo(nil, deps); err == nil {
		t.Fatal("MountCodeDeadCodeCrossRepo(nil, deps) = nil, want the nil-mux error")
	}
	if err := coreserve.MountCodeDeadCodeCrossRepo(http.NewServeMux(), deps); err != nil {
		t.Fatalf("MountCodeDeadCodeCrossRepo(fresh mux, build deps) = %v, want nil", err)
	}
}

// TestApplyCodeDeadCodeCrossRepoComputeWiresHandlerWithGraph pins
// the Neo4j leg: ON with the shared graph present wires the lane
// through graph.Reader() and the canonical cross-repo request
// still answers locally with zero core contact.
func TestApplyCodeDeadCodeCrossRepoComputeWiresHandlerWithGraph(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	stores, db := deadCrossRepoScriptedStores(t)
	stores.graph = openLazyCodeGraphForBoot(t)
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeDeadCodeCrossRepoCompute(srv, bootEnv(map[string]string{api.DeadCodeCrossRepoComputeEnvVar: "1"}), (&deadCrossRepoCountingSource{handler: http.NewServeMux(), stores: stores}).source, nil); err != nil {
		t.Fatal(err)
	}
	rec := bootServeDeadCodeCrossRepo(srv, `{"repo_id":"repository:r1","language":"go"}`)
	if rec.Code != http.StatusOK || db.queries.Load() == 0 {
		t.Errorf("wired with graph = %d %s (statements %d), want the local answer from the content pool", rec.Code, rec.Body.String(), db.queries.Load())
	}
}

// TestApplyCodeDeadCodeCrossRepoComputeRefusesOnSourceError pins the
// boot refusal of invalid stores configuration.
func TestApplyCodeDeadCodeCrossRepoComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeDeadCodeCrossRepoCompute(srv, bootEnv(map[string]string{api.DeadCodeCrossRepoComputeEnvVar: "1"}), (&deadCrossRepoCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.DeadCodeCrossRepoComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}

// TestApplyCodeDeadCodeCrossRepoComputeWiresHandler pins the wired
// lane: ON with the stores answers the canonical cross-repo
// request locally through core's mount with zero core contact.
func TestApplyCodeDeadCodeCrossRepoComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	stores, db := deadCrossRepoScriptedStores(t)
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeDeadCodeCrossRepoCompute(srv, bootEnv(map[string]string{api.DeadCodeCrossRepoComputeEnvVar: "1"}), (&deadCrossRepoCountingSource{handler: http.NewServeMux(), stores: stores}).source, nil); err != nil {
		t.Fatal(err)
	}
	rec := bootServeDeadCodeCrossRepo(srv, `{"repo_id":"repository:r1","language":"go"}`)
	if rec.Code != http.StatusOK || db.queries.Load() == 0 {
		t.Errorf("wired = %d %s (statements %d), want the local answer from the content pool", rec.Code, rec.Body.String(), db.queries.Load())
	}
}
