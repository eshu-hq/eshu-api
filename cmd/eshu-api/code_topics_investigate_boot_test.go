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

// Code-topics-investigate compute boot pins (satellite
// eshu-hq/eshu-api#397): the flag-gated wiring of the
// topics-investigate dark lane over the shared code-stores runtime,
// mirroring the code-cypher boot shape
// (cmd/eshu-api/code_cypher_boot_test.go at f1e6498). OFF never
// calls the stores source; ON wires the boot-built handler over the
// shared content pool; a source error refuses the boot; missing or
// unopened pieces degrade with the boot continuing — a nil lane
// handler answers the dest local 503, a mount over a nil content
// pool answers core's own store-unavailable 503.

// codeTopicsInvestigateCountingSource is a counting codeStoresSource.
type codeTopicsInvestigateCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *codeTopicsInvestigateCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// topicsInvestigateScriptedDB answers core's content
// topic-investigation statement with one scripted entity evidence
// row and counts statements, so the wired leg drives the real
// coreserve mount without a server.
type topicsInvestigateScriptedDB struct{ queries atomic.Int32 }

func (d *topicsInvestigateScriptedDB) Connect(context.Context) (driver.Conn, error) {
	return topicsInvestigateScriptedConn{d: d}, nil
}

func (d *topicsInvestigateScriptedDB) Driver() driver.Driver {
	return topicsInvestigateScriptedDriver{}
}

type topicsInvestigateScriptedDriver struct{}

func (topicsInvestigateScriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type topicsInvestigateScriptedConn struct{ d *topicsInvestigateScriptedDB }

func (topicsInvestigateScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (topicsInvestigateScriptedConn) Close() error { return nil }
func (topicsInvestigateScriptedConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}
func (topicsInvestigateScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c topicsInvestigateScriptedConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if strings.Contains(query, "entity_probe") {
		return &topicsInvestigateScriptedRows{rows: [][]driver.Value{
			{
				"entity", "repository:r1", "a.go", "e1", "Authenticate", "Function",
				"go", int64(1), int64(10), "auth", int64(1), false,
			},
		}}, nil
	}
	return &topicsInvestigateScriptedRows{}, nil
}

type topicsInvestigateScriptedRows struct {
	rows [][]driver.Value
	pos  int
}

func (r *topicsInvestigateScriptedRows) Columns() []string {
	if len(r.rows) == 0 {
		return []string{"id", "name", "path"}
	}
	return make([]string, len(r.rows[0]))
}
func (r *topicsInvestigateScriptedRows) Close() error { return nil }

func (r *topicsInvestigateScriptedRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// topicsInvestigateBootStores opens a scripted content pool for the
// wired leg: the same mount input the boot builds over.
func topicsInvestigateBootStores(t *testing.T) (*codeStores, *topicsInvestigateScriptedDB) {
	t.Helper()
	d := &topicsInvestigateScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return &codeStores{contentDB: db}, d
}

// bootServeTopicsInvestigate runs one shared-key topics-investigate
// POST through srv.
func bootServeTopicsInvestigate(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/topics/investigate", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// codeTopicsInvestigateBootBody is a valid investigation request
// naming a canonical repository id, the only selector class the
// dark lane resolves.
const codeTopicsInvestigateBootBody = `{"topic":"authentication flow","repo_id":"repository:r1"}`

// TestApplyCodeTopicsInvestigateComputeOffReadsOnlyTheFlag pins the
// dark default: with the flag off only the flag is read, the stores
// source is never called, and the call forwards to core. A sibling
// lane flag being on must not enable this lane.
func TestApplyCodeTopicsInvestigateComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeTopicsInvestigateComputeEnvVar: "",
		api.CodeFlowTaintPathComputeEnvVar:     "true",
	}}
	src := &codeTopicsInvestigateCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeTopicsInvestigateCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeTopicsInvestigateComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeTopicsInvestigate(srv, codeTopicsInvestigateBootBody)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeTopicsInvestigateComputeOnWiresHandler pins the ON
// wiring: the boot-built handler (core's topic-investigation mount
// over the shared content pool) answers locally with the scripted
// entity page — an unconfigured lane would answer 503 instead —
// with zero core contact.
func TestApplyCodeTopicsInvestigateComputeOnWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	stores, db := topicsInvestigateBootStores(t)
	src := &codeTopicsInvestigateCountingSource{
		handler: http.NewServeMux(),
		stores:  stores,
	}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeTopicsInvestigateCompute(srv, bootEnv(map[string]string{api.CodeTopicsInvestigateComputeEnvVar: "true"}), src.source, nil); err != nil {
		t.Fatalf("ON = %v", err)
	}
	if src.calls.Load() == 0 {
		t.Fatal("ON never called the stores source, want the shared stores read")
	}
	rec := bootServeTopicsInvestigate(srv, codeTopicsInvestigateBootBody)
	if rec.Code != http.StatusOK || db.queries.Load() == 0 {
		t.Errorf("ON wired = %d %q (statements %d), want the local answer from core's reader", rec.Code, rec.Body.String(), db.queries.Load())
	}
}

// TestApplyCodeTopicsInvestigateComputeWithMissingPiecesDegrades
// pins the half-configured lane: ON with a missing piece, no
// stores, or a source that returned nothing still boots, logs one
// error naming the pieces, and answers 503 — never a forward. A
// nil lane handler answers the dest local 503 naming the lane; a
// mount over a nil content pool answers core's own
// store-unavailable 503.
func TestApplyCodeTopicsInvestigateComputeWithMissingPiecesDegrades(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
		local  bool
	}{
		"no source in build":   {nil, "code stores (no source in this build)", true},
		"source returned none": {(&codeTopicsInvestigateCountingSource{}).source, "code stores (source returned none)", true},
		"no stores":            {(&codeTopicsInvestigateCountingSource{handler: mux}).source, "code stores (source returned none)", true},
		"missing pieces":       {(&codeTopicsInvestigateCountingSource{handler: mux, stores: &codeStores{}, missing: []string{"code stores (no content DSN)"}}).source, "code stores (no content DSN)", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCodeTopicsInvestigateCompute(srv, bootEnv(map[string]string{api.CodeTopicsInvestigateComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeTopicsInvestigate(srv, codeTopicsInvestigateBootBody)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%d %s, want a local 503, never a forward", rec.Code, rec.Body.String())
			}
			if tc.local {
				if !strings.Contains(rec.Body.String(), "code-topics investigate compute is not configured") {
					t.Errorf("degrade body = %q, want the lane unconfigured message", rec.Body.String())
				}
			} else if !strings.Contains(rec.Body.String(), "code topic investigation backend is unavailable") {
				t.Errorf("degrade body = %q, want core's own 503 bytes", rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("degrade carries Retry-After %q, want the permanent 503", rec.Header().Get("Retry-After"))
			}
		})
	}
}

// TestApplyCodeTopicsInvestigateComputeRefusesOnSourceError pins
// the boot refusal of invalid shared-stores configuration.
func TestApplyCodeTopicsInvestigateComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid shared stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeTopicsInvestigateCompute(srv, bootEnv(map[string]string{api.CodeTopicsInvestigateComputeEnvVar: "1"}), (&codeTopicsInvestigateCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeTopicsInvestigateComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}
