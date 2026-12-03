// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-structure inventory flag-gated lane matrix (satellite
// eshu-hq/eshu-api#395, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve mount+reader on a scripted database, core's answer
// order, and the unconfigured fail-closed shapes. The ON legs drive
// the production mux (srv.Handler end to end), so the
// W6c wave terminal hookup is covered: OFF relays core bytes, ON
// serves locally. The behavioral P-READ proof lives in
// api/code_structure_inventory_proof_test.go; the span-series half
// belongs to the base boot tests that own the content connector.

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

// codeStructureInventoryCanonicalBody is a valid inventory request
// naming a canonical repository id, the only selector class the
// dark lane resolves (Neo4j nil).
const codeStructureInventoryCanonicalBody = `{"repo_id":"repository:r1"}`

// codeStructureInventoryFileCountBody exercises the second store
// method (CountStructuralInventoryByFile) through the same mount.
const codeStructureInventoryFileCountBody = `{"repo_id":"repository:r1","inventory_kind":"function_count_by_file"}`

// codeStructureInventoryNameBody names a slug only prod resolves:
// the dark lane answers core's 400 from the resolution read.
const codeStructureInventoryNameBody = `{"repo_id":"my-repo"}`

// codeStructureInventoryDB is a database/sql connector that answers
// core's content-entities inventory statements with one scripted
// Function row (or one file-count row) and counts statements. It
// lets the lane tests drive the REAL coreserve content reader and
// handler without a server. err, when set, fails every statement.
type codeStructureInventoryDB struct {
	queries atomic.Int32
	err     error
}

// Connect answers core's statements on a fresh connection; the
// database is its own database/sql connector (the
// codeFlowCfgDB precedent), opened with sql.OpenDB.
func (d *codeStructureInventoryDB) Connect(context.Context) (driver.Conn, error) {
	return codeStructureInventoryConn{d: d}, nil
}

func (d *codeStructureInventoryDB) Driver() driver.Driver { return codeStructureInventoryDriver{} }

type codeStructureInventoryDriver struct{}

func (codeStructureInventoryDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeStructureInventoryConn struct{ d *codeStructureInventoryDB }

func (codeStructureInventoryConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeStructureInventoryConn) Close() error { return nil }
func (codeStructureInventoryConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}

// CheckNamedValue accepts every argument as is (core binds strings,
// ints, and string slices).
func (codeStructureInventoryConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeStructureInventoryConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	switch {
	case strings.Contains(query, "function_count"):
		return &codeStructureInventoryRows{rows: [][]driver.Value{
			{"repository:r1", "a.go", "go", int64(3)},
		}}, nil
	case strings.Contains(query, "FROM content_entities"):
		return &codeStructureInventoryRows{rows: [][]driver.Value{{
			"e1", "repository:r1", "a.go", "Function", "F",
			int64(1), int64(10), "go", "package a",
			[]byte(`{"docstring":"does F"}`),
		}}}, nil
	default:
		// Repository-resolution reads: empty answers the
		// selector's 400, as core's own mux answers it.
		return &codeStructureInventoryRows{}, nil
	}
}

type codeStructureInventoryRows struct {
	rows [][]driver.Value
	pos  int
}

func (r *codeStructureInventoryRows) Columns() []string {
	if len(r.rows) == 0 {
		return []string{"id", "name", "path"}
	}
	return make([]string, len(r.rows[0]))
}
func (r *codeStructureInventoryRows) Close() error { return nil }

func (r *codeStructureInventoryRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeStructureInventoryHandler mounts the real coreserve
// structure-inventory handler over db through core's own content
// reader constructor: the exact handler the boot attaches.
func codeStructureInventoryHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeStructureInventory(mux, coreserve.CodeInvestigationDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeStructureInventory: %v", err)
	}
	return mux
}

// codeStructureInventoryScriptedHandler is
// codeStructureInventoryHandler over a fresh scripted database,
// with the database for statement counts.
func codeStructureInventoryScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeStructureInventoryDB) {
	t.Helper()
	d := &codeStructureInventoryDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeStructureInventoryHandler(t, db), d
}

// codeStructureInventoryServer builds a server with the lane ON
// over handler, a live stub core, and a counting transport,
// returning the production handler. A nil handler leaves the lane
// unconfigured.
func codeStructureInventoryServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeStructureInventoryCompute(true)
	if handler != nil {
		srv.WithCodeStructureInventoryHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeStructureInventoryRequest builds one shared-key POST. The v1
// spelling stays raw so the production mux proves the alias
// rewrite end to end.
func codeStructureInventoryRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveCodeStructureInventory sends one shared-key POST through
// handler (the production mux for every leg).
func serveCodeStructureInventory(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, codeStructureInventoryRequest(target, body, accept))
	return rec
}

// codeStructureInventoryReferenceAnswer is what the pinned
// coreserve handler writes for body when mounted directly, with
// core's shared principal injected the way the local lane injects
// it: the reference bytes the lane must reproduce. The reference
// always mounts at the v0 path; the mux call carries the test
// target (including the v1 alias spelling).
func codeStructureInventoryReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeStructureInventoryScriptedHandler(t, queryErr)
	req := codeStructureInventoryRequest(codeStructureInventoryPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeStructureInventoryComputeFlagParses pins the flag forms
// and that no sibling flag enables this lane: every other entry of
// the canonical code dark-lane list plus the adjacent flow, auth,
// and delta-union flags.
func TestCodeStructureInventoryComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeStructureInventoryComputeEnvVar != "ESHU_API_CODE_STRUCTURE_INVENTORY_COMPUTE" {
		t.Fatalf("flag name = %q", CodeStructureInventoryComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeStructureInventoryComputeEnabled(func(key string) string {
			if key == CodeStructureInventoryComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	siblings := []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, CodeFlowReachingDefComputeEnvVar, CodeFlowTaintPathComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar}
	for _, envVar := range codeStoresComputeEnvVars {
		if envVar == CodeStructureInventoryComputeEnvVar {
			continue
		}
		siblings = append(siblings, envVar)
	}
	for _, sibling := range siblings {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeStructureInventoryComputeEnabled(only) {
			t.Errorf("%s must not enable the structure-inventory lane", sibling)
		}
	}
	t.Setenv(CodeStructureInventoryComputeEnvVar, "")
	if CodeStructureInventoryComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeStructureInventoryCensus is the static half of the
// zero-core claim for the structure-inventory ON lane.
func TestCodeStructureInventoryCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/structure/inventory", Handler: "Server.serveCodeStructureInventoryLocal", Credential: "shared-key"},
	})
}

// TestCodeStructureInventoryOnServesLocally pins the ON success
// path: byte parity with the directly mounted coreserve handler in
// both negotiated shapes, the v1 alias, one statement per call, and
// no core contact. The scripted row carries one Function entity, so
// the reference answer is the exact shaped inventory page —
// asserted here, never invented.
func TestCodeStructureInventoryOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeStructureInventoryScriptedHandler(t, nil)
	_, production, core, counter := codeStructureInventoryServer(t, handler, nil)
	for _, tc := range []struct {
		target, body, accept string
	}{
		{codeStructureInventoryPath, codeStructureInventoryCanonicalBody, ""},
		{codeStructureInventoryPath, codeStructureInventoryCanonicalBody, EnvelopeMIME},
		{"/api/v1/code/structure/inventory", codeStructureInventoryCanonicalBody, ""},
		{codeStructureInventoryPath, codeStructureInventoryFileCountBody, ""},
	} {
		want := codeStructureInventoryReferenceAnswer(t, tc.body, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"count":1`) {
			t.Fatalf("%s: reference answer = %d %.200q, want a 200 page with one result", tc.target, want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeStructureInventory(production, tc.target, tc.body, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %.200q\nwant %d %.200q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != 1 {
			t.Errorf("%s: statements = %d, want 1", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "structure-inventory ON success")

	slash := serveCodeStructureInventory(production, codeStructureInventoryPath+"/", codeStructureInventoryCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeStructureInventoryOffRollbackRelaysByteForByte pins the
// OFF lane and the exact rollback: flag off relays core bytes
// through the production mux (the wave still carries today's
// forward), ON answers locally with no new core hit, off again
// restores the same bytes.
func TestCodeStructureInventoryOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeStructureInventoryScriptedHandler(t, nil)
	srv, production, core, counter := codeStructureInventoryServer(t, handler, nil)
	srv.WithCodeStructureInventoryCompute(false)

	off := serveCodeStructureInventory(production, codeStructureInventoryPath, codeStructureInventoryCanonicalBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeStructureInventoryCompute(true)
	if on := serveCodeStructureInventory(production, codeStructureInventoryPath, codeStructureInventoryCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeStructureInventoryCompute(false)
	back := serveCodeStructureInventory(production, codeStructureInventoryPath, codeStructureInventoryCanonicalBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeStructureInventoryOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (dest local 503) and the
// literal-nil reader (core's own store-unavailable 503), zero core
// contact either way.
func TestCodeStructureInventoryOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeStructureInventoryServer(t, nil, nil)
	rec := serveCodeStructureInventory(production, codeStructureInventoryPath, codeStructureInventoryCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	emptyDeps := func() http.Handler {
		mux := http.NewServeMux()
		if err := coreserve.MountCodeStructureInventory(mux, coreserve.CodeInvestigationDeps{
			Content: coreserve.NewCodeContentReader(nil, nil),
		}); err != nil {
			t.Fatalf("MountCodeStructureInventory: %v", err)
		}
		return mux
	}()
	_, production2, core2, _ := codeStructureInventoryServer(t, emptyDeps, nil)
	rec = serveCodeStructureInventory(production2, codeStructureInventoryPath, codeStructureInventoryCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"structural inventory content index is unavailable"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q Retry-After %q, want core's permanent 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core2.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core2.hits)
	}
}

// TestCodeStructureInventoryWaveTerminalSelector pins the selector:
// structure/inventory takes the flag switch, and topics/investigate
// keeps the core forward even with the flag on. The wave still
// carries both entries.
func TestCodeStructureInventoryWaveTerminalSelector(t *testing.T) {
	t.Parallel()

	handler, db := codeStructureInventoryScriptedHandler(t, nil)
	srv, _, core, _ := codeStructureInventoryServer(t, handler, nil)
	foundInventory, foundTopics := false, false
	for _, entry := range codeInvestigationWave {
		body := codeStructureInventoryCanonicalBody
		if entry.Path != codeStructureInventoryPath {
			body = codeInvestigationTopicsBodies[0]
		}
		rec := httptest.NewRecorder()
		before := core.hits
		srv.codeInvestigationWaveTerminal(entry)(rec, codeStructureInventoryRequest(entry.Path, body, ""))
		local := core.hits == before
		if entry.Path == codeStructureInventoryPath {
			foundInventory = true
			if !local || rec.Code != http.StatusOK {
				t.Errorf("%s: %d with core hits +%d, want the local answer", entry.Path, rec.Code, core.hits-before)
			}
			continue
		}
		if entry.Path == codeInvestigationTopicsPath {
			foundTopics = true
		}
		if local {
			t.Errorf("%s %s: answered locally, want the core forward", entry.Method, entry.Path)
			continue
		}
		if core.hits != before+1 || rec.Body.String() != core.body {
			t.Errorf("%s %s: core hits +%d body %q, want the relayed core bytes", entry.Method, entry.Path, core.hits-before, rec.Body.String())
		}
	}
	if !foundInventory || !foundTopics {
		t.Fatal("codeInvestigationWave no longer carries both entries")
	}
	if db.queries.Load() != 1 {
		t.Errorf("statements = %d, want 1", db.queries.Load())
	}
}

// TestCodeStructureInventoryOnCoreOrder pins core's answer order on
// the structure-inventory ON lane against the directly mounted
// handler's bytes: the documented name-selector 400 and the
// scope-filter 400 (prod resolves names; the dark lane has no
// Neo4j).
func TestCodeStructureInventoryOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"name selector", codeStructureInventoryNameBody},
		{"missing scope filter", `{}`},
	} {
		handler, _ := codeStructureInventoryScriptedHandler(t, nil)
		_, production, core, counter := codeStructureInventoryServer(t, handler, nil)
		want := codeStructureInventoryReferenceAnswer(t, tc.body, "", nil)
		rec := serveCodeStructureInventory(production, codeStructureInventoryPath, tc.body, "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if tc.name == "name selector" && !strings.Contains(rec.Body.String(), `did not match any indexed repository`) {
			t.Errorf("%s: body = %q, want core's selector 400", tc.name, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits %d, want 0", tc.name, core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}
