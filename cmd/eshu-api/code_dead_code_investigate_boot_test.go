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
)

// bootServeDeadCodeInvestigate runs one shared-key dead-code
// investigate POST through srv.
func bootServeDeadCodeInvestigate(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/dead-code/investigate", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// deadCodeInvestigateCountingSource is a counting codeStoresSource.
// A nil handler with empty missing would break the source contract
// (the production runtime never returns it); legs that need the
// wired path set handler to an empty shared mux.
type deadCodeInvestigateCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *deadCodeInvestigateCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// deadCodeInvestigateScriptedDB answers every content statement with
// zero rows: the empty-candidates page.
type deadCodeInvestigateScriptedDB struct{ queries atomic.Int32 }

func (d *deadCodeInvestigateScriptedDB) Connect(context.Context) (driver.Conn, error) {
	return deadCodeInvestigateScriptedConn{d}, nil
}

func (d *deadCodeInvestigateScriptedDB) Driver() driver.Driver {
	return deadCodeInvestigateScriptedDriver{}
}

type deadCodeInvestigateScriptedDriver struct{}

func (deadCodeInvestigateScriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type deadCodeInvestigateScriptedConn struct {
	d *deadCodeInvestigateScriptedDB
}

func (deadCodeInvestigateScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (deadCodeInvestigateScriptedConn) Close() error { return nil }
func (deadCodeInvestigateScriptedConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}
func (deadCodeInvestigateScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c deadCodeInvestigateScriptedConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	return deadCodeInvestigateScriptedRows{}, nil
}

type deadCodeInvestigateScriptedRows struct{}

func (deadCodeInvestigateScriptedRows) Columns() []string         { return make([]string, 9) }
func (deadCodeInvestigateScriptedRows) Close() error              { return nil }
func (deadCodeInvestigateScriptedRows) Next([]driver.Value) error { return io.EOF }

// deadCodeInvestigateScriptedStores opens a scripted content pool
// with no graph: the canonical investigate resolves corpus-wide
// without a catalog.
func deadCodeInvestigateScriptedStores(t *testing.T) (*codeStores, *deadCodeInvestigateScriptedDB) {
	t.Helper()
	d := &deadCodeInvestigateScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return &codeStores{contentDB: db}, d
}

// TestApplyCodeDeadCodeInvestigateComputeOffReadsOnlyTheFlag pins
// the dark default: with the flag off only the flag is read, the
// stores source is never called, and the call forwards to core.
func TestApplyCodeDeadCodeInvestigateComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.DeadCodeInvestigateComputeEnvVar: ""}}
	src := &deadCodeInvestigateCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeDeadCodeInvestigateCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.DeadCodeInvestigateComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeDeadCodeInvestigate(srv, `{"language":"go"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeDeadCodeInvestigateComputeWithMissingStoresServesLocal503
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and answers the local 503 over
// the unconfigured lane without forwarding.
func TestApplyCodeDeadCodeInvestigateComputeWithMissingStoresServesLocal503(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
	}{
		"missing pieces": {(&deadCodeInvestigateCountingSource{stores: &codeStores{}, missing: []string{"content pool (ESHU_CODE_CONTENT_DSN)"}}).source, "content pool"},
		"no source":      {nil, "no source in this build"},
		"no handler":     {(&deadCodeInvestigateCountingSource{}).source, "source returned none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeDeadCodeInvestigateCompute(srv, bootEnv(map[string]string{api.DeadCodeInvestigateComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeDeadCodeInvestigate(srv, `{"language":"go"}`)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "dead-code investigate compute is not configured") {
				t.Errorf("%d %s, want the lane's unconfigured 503, never a forward", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestApplyCodeDeadCodeInvestigateComputeRefusesOnSourceError pins
// the boot refusal of invalid stores configuration.
func TestApplyCodeDeadCodeInvestigateComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeDeadCodeInvestigateCompute(srv, bootEnv(map[string]string{api.DeadCodeInvestigateComputeEnvVar: "1"}), (&deadCodeInvestigateCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.DeadCodeInvestigateComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}

// TestApplyCodeDeadCodeInvestigateComputeWiresHandler pins the wired
// lane: ON with the stores answers the canonical investigate
// locally through core's mount with zero core contact.
func TestApplyCodeDeadCodeInvestigateComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	stores, db := deadCodeInvestigateScriptedStores(t)
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeDeadCodeInvestigateCompute(srv, bootEnv(map[string]string{api.DeadCodeInvestigateComputeEnvVar: "1"}), (&deadCodeInvestigateCountingSource{handler: http.NewServeMux(), stores: stores}).source, nil); err != nil {
		t.Fatal(err)
	}
	rec := bootServeDeadCodeInvestigate(srv, `{"language":"go"}`)
	if rec.Code != http.StatusOK || db.queries.Load() == 0 {
		t.Errorf("wired = %d %s (statements %d), want the local answer from the content pool", rec.Code, rec.Body.String(), db.queries.Load())
	}
}
