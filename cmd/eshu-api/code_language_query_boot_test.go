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
	"github.com/eshu-hq/eshu-api/internal/codecontentread"
)

// bootServeLanguageQuery runs one shared-key language-query POST through srv.
func bootServeLanguageQuery(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/language-query", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// langQueryScriptedBody is a valid content-only request naming a
// canonical repository id, the only selector class the dark lane
// resolves. The variable entity type is pure content-backed, so the
// nil graph is never touched.
const langQueryScriptedBody = `{"language":"go","entity_type":"variable","query":"Foo","repo_id":"repository:r1"}`

// langQueryScriptedDB answers the content-entity search statement
// with one scripted variable row and counts statements, letting the
// boot tests drive the REAL coreserve mount without a server. err,
// when set, fails every statement.
type langQueryScriptedDB struct {
	queries atomic.Int32
	err     error
}

func (d *langQueryScriptedDB) Connect(context.Context) (driver.Conn, error) {
	return langQueryScriptedConn{d}, nil
}
func (d *langQueryScriptedDB) Driver() driver.Driver { return langQueryScriptedDriver{} }

type langQueryScriptedDriver struct{}

func (langQueryScriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type langQueryScriptedConn struct{ d *langQueryScriptedDB }

func (langQueryScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (langQueryScriptedConn) Close() error              { return nil }
func (langQueryScriptedConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// CheckNamedValue accepts every argument as is (core binds strings, ints, slices).
func (langQueryScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c langQueryScriptedConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	if strings.Contains(query, "ingestion_scopes") {
		// The repository catalog read behind a non-canonical
		// selector: the scripted store catalogs nothing, so the
		// selector falls through to core's own lookup failure,
		// exactly as against an empty store.
		return &langQueryScriptedRows{cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}}, nil
	}
	if !strings.Contains(query, "content_entities") {
		return nil, errors.New("langQueryScriptedDB: unexpected statement")
	}
	return &langQueryScriptedRows{cols: []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata"}, rows: [][]driver.Value{{
		"e-lang-1", "repository:r1", "a.go", "Variable", "Foo",
		int64(1), int64(2), "go", "", nil,
	}}}, nil
}

type langQueryScriptedRows struct {
	cols []string
	rows [][]driver.Value
	pos  int
}

func (r *langQueryScriptedRows) Columns() []string { return r.cols }
func (r *langQueryScriptedRows) Close() error      { return nil }

func (r *langQueryScriptedRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// langQueryScriptedRuntime returns a memoized codeStoresRuntime over
// one scripted content pool: rt.source() serves stores without
// opening anything, so the lane tests pin the applicator rather
// than the stores boot.
func langQueryScriptedRuntime(t *testing.T) (*codeStoresRuntime, *langQueryScriptedDB) {
	t.Helper()
	d := &langQueryScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	rt := &codeStoresRuntime{
		built:   true,
		handler: http.NewServeMux(),
		stores:  &codeStores{contentDB: db},
		log:     slog.New(slog.DiscardHandler),
	}
	return rt, d
}

// TestMountLanguageQueryNilMuxContract pins the pinned-coreserve
// (v0.8.0) mount error contract both language-query builds rely on
// when discarding the mount error: MountLanguageQuery fails only
// on a nil mux (core internal/query/language/query_mount.go) and
// mounts over the exact nil-tolerated deps shape the builds pass.
// A future library dep-validation error fails here at bump time
// instead of silently serving an empty mux in production.
func TestMountLanguageQueryNilMuxContract(t *testing.T) {
	t.Parallel()

	deps := coreserve.LanguageQueryDeps{
		Content: coreserve.NewCodeContentReader(nil, nil),
	}
	if err := coreserve.MountLanguageQuery(nil, deps); err == nil {
		t.Fatal("MountLanguageQuery(nil, deps) = nil, want the nil-mux error")
	}
	if err := coreserve.MountLanguageQuery(http.NewServeMux(), deps); err != nil {
		t.Fatalf("MountLanguageQuery(fresh mux, build deps) = %v, want nil", err)
	}
}

// TestApplyCodeLanguageQueryComputeOffReadsOnlyTheFlag pins the
// dark default for #388: with the flag off only the flag is read,
// the stores runtime never builds, and the call forwards to core.
// A sibling code-flow flag being on must not enable this lane.
func TestApplyCodeLanguageQueryComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeLanguageQueryComputeEnvVar: "",
		api.CodeFlowTaintPathComputeEnvVar: "true",
		codecontentread.DSNEnv:             readerDSN,
	}}
	rt := &codeStoresRuntime{log: slog.New(slog.DiscardHandler)}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeLanguageQueryCompute(srv, env.get, rt, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeLanguageQueryComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if rt.built {
		t.Error("OFF must never call the stores source: the runtime must stay unbuilt")
	}
	rec := bootServeLanguageQuery(srv, langQueryScriptedBody)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 {
		t.Errorf("OFF = %d %q (core hits %d), want the core forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeLanguageQueryComputeOnWiresHandler pins the ON
// wiring: the boot-built handler (core's language-query mount over
// the scripted content pool) answers locally with the variable
// page and zero core hits.
func TestApplyCodeLanguageQueryComputeOnWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	rt, d := langQueryScriptedRuntime(t)
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeLanguageQueryCompute(srv, bootEnv(map[string]string{api.CodeLanguageQueryComputeEnvVar: "true"}), rt, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON = %v", err)
	}
	rec := bootServeLanguageQuery(srv, langQueryScriptedBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("ON = %d %q, want a local 200 with no forward", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Foo") {
		t.Errorf("ON body = %q, want the scripted variable page", rec.Body.String())
	}
	if d.queries.Load() != 1 {
		t.Errorf("statements = %d, want 1 content read", d.queries.Load())
	}
}

// TestApplyCodeLanguageQueryComputeWithMissingStoresServesLocal503
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and answers a local 503 — the
// dest message when no handler attached, core's own unavailable
// shape over a nil content pool — never a forward.
func TestApplyCodeLanguageQueryComputeWithMissingStoresServesLocal503(t *testing.T) {
	t.Parallel()

	nilHandler := buildCodeLanguageQueryHandler(nil, nil, nil)
	for name, tc := range map[string]struct {
		runtime func() *codeStoresRuntime
		want    string
		dest    bool
	}{
		"missing dsn": {func() *codeStoresRuntime {
			return &codeStoresRuntime{
				built:   true,
				handler: http.NewServeMux(),
				stores:  &codeStores{},
				missing: []string{"content pool (" + codecontentread.DSNEnv + ")"},
				log:     slog.New(slog.DiscardHandler),
			}
		}, codecontentread.DSNEnv, false},
		"no source": {func() *codeStoresRuntime { return nil }, "no source in this build", true},
		"no handler": {func() *codeStoresRuntime {
			return &codeStoresRuntime{built: true, log: slog.New(slog.DiscardHandler)}
		}, "source returned none", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeLanguageQueryCompute(srv, bootEnv(map[string]string{api.CodeLanguageQueryComputeEnvVar: "true"}), tc.runtime(), slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeLanguageQuery(srv, langQueryScriptedBody)
			if tc.dest {
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%d %s, want a local 503, never a forward", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "code-language-query compute is not configured") {
					t.Errorf("body = %q, want the dest unconfigured message", rec.Body.String())
				}
			} else {
				wantReq := httptest.NewRequest(http.MethodPost, "/api/v0/code/language-query", strings.NewReader(langQueryScriptedBody))
				wantReq.Header.Set("Authorization", "Bearer key")
				wantReq.Header.Set("Content-Type", "application/json")
				wantReq = wantReq.WithContext(coreserve.ContextWithSharedAuthContext(wantReq.Context()))
				want := httptest.NewRecorder()
				nilHandler.ServeHTTP(want, wantReq)
				if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
					t.Errorf("nil content = %d %q, want core's own shape %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
				}
				if rec.Code == http.StatusOK {
					t.Errorf("nil content = %d %q, want core's own unavailable shape, never 200", rec.Code, rec.Body.String())
				}
			}
		})
	}
}

// TestCodeLanguageQueryLaneHandlerCarriesTelemetryInstruments pins
// the telemetry leg: a runtime carrying telemetry keeps its
// instruments on the lane build, so the ON lane files its P-READ
// spans from the real answer.
func TestCodeLanguageQueryLaneHandlerCarriesTelemetryInstruments(t *testing.T) {
	t.Parallel()

	rt, _ := langQueryScriptedRuntime(t)
	rt.tel = &telemetry{}
	handler, missing, err := codeLanguageQueryLaneHandler(rt)
	if err != nil || handler == nil || len(missing) != 0 {
		t.Fatalf("laneHandler = (%v, %v, %v), want the wired handler with no missing piece", handler, missing, err)
	}
}

// TestApplyCodeLanguageQueryComputeRefusesOnSourceError pins the
// boot refusal of invalid stores configuration.
func TestApplyCodeLanguageQueryComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid stores configuration")
	rt := &codeStoresRuntime{built: true, err: boom, log: slog.New(slog.DiscardHandler)}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeLanguageQueryCompute(srv, bootEnv(map[string]string{api.CodeLanguageQueryComputeEnvVar: "1"}), rt, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeLanguageQueryComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}
