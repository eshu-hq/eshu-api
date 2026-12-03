// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-topics investigation flag-gated lane matrix (satellite
// eshu-hq/eshu-api#397, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve mount+reader on a scripted database, core's answer
// order, and the unconfigured fail-closed shapes. The ON and OFF
// legs drive the production mux (srv.Handler): the W6c wave
// terminal (codeInvestigationWaveTerminal) routes topics/investigate
// through the flag switch behind the untouched gate, so both lanes
// ride the real route. The behavioral P-READ proof lives in
// api/code_topics_investigate_proof_test.go; the span-series half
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

// codeTopicsInvestigateCanonicalBody is a valid investigation
// request naming a canonical repository id, the only selector class
// the dark lane resolves (Neo4j nil).
const codeTopicsInvestigateCanonicalBody = `{"topic":"authentication flow","repo_id":"repository:r1"}`

// codeTopicsInvestigateQueryBody exercises the query alias the
// handler accepts as the topic when topic is empty.
const codeTopicsInvestigateQueryBody = `{"query":"authentication flow","repo_id":"repository:r1"}`

// codeTopicsInvestigateTermsBody exercises an explicit term list
// through the same mount.
const codeTopicsInvestigateTermsBody = `{"topic":"authentication flow","terms":["auth"],"repo_id":"repository:r1"}`

// codeTopicsInvestigateNameBody names a slug only prod resolves:
// the dark lane answers core's 400 from the resolution read.
const codeTopicsInvestigateNameBody = `{"topic":"authentication flow","repo_id":"my-repo"}`

// codeTopicsInvestigateDB is a database/sql connector that answers
// core's content topic-investigation statement with one scripted
// entity evidence row and counts statements. It lets the lane
// tests drive the REAL coreserve content reader and handler
// without a server. err, when set, fails every statement.
type codeTopicsInvestigateDB struct {
	queries atomic.Int32
	err     error
}

// Connect answers core's statements on a fresh connection; the
// database is its own database/sql connector (the
// codeFlowCfgDB precedent), opened with sql.OpenDB.
func (d *codeTopicsInvestigateDB) Connect(context.Context) (driver.Conn, error) {
	return codeTopicsInvestigateConn{d: d}, nil
}

func (d *codeTopicsInvestigateDB) Driver() driver.Driver { return codeTopicsInvestigateDriver{} }

type codeTopicsInvestigateDriver struct{}

func (codeTopicsInvestigateDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeTopicsInvestigateConn struct{ d *codeTopicsInvestigateDB }

func (codeTopicsInvestigateConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeTopicsInvestigateConn) Close() error { return nil }
func (codeTopicsInvestigateConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}

// CheckNamedValue accepts every argument as is (core binds strings,
// ints, and string slices).
func (codeTopicsInvestigateConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeTopicsInvestigateConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	switch {
	case strings.Contains(query, "entity_probe"):
		// The single-statement topic read: source_kind,
		// repo_id, relative_path, entity_id, entity_name,
		// entity_type, language, start_line, end_line,
		// matched_terms, score, pool_truncated.
		return &codeTopicsInvestigateRows{rows: [][]driver.Value{
			{
				"entity", "repository:r1", "a.go", "e1", "Authenticate", "Function",
				"go", int64(1), int64(10), "auth", int64(1), false,
			},
		}}, nil
	default:
		// Repository-resolution reads: empty rows leave the
		// selector unresolved, which the lane answers with the
		// 400 pinned by TestCodeTopicsInvestigateOnCoreOrder.
		return &codeTopicsInvestigateRows{}, nil
	}
}

type codeTopicsInvestigateRows struct {
	rows [][]driver.Value
	pos  int
}

func (r *codeTopicsInvestigateRows) Columns() []string {
	if len(r.rows) == 0 {
		return []string{"id", "name", "path"}
	}
	return make([]string, len(r.rows[0]))
}
func (r *codeTopicsInvestigateRows) Close() error { return nil }

func (r *codeTopicsInvestigateRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeTopicsInvestigateHandler builds the real coreserve
// topic-investigation handler over db through the production
// builder (buildCodeTopicsInvestigateHandler) and core's own
// content reader constructor: the exact handler the boot attaches.
func codeTopicsInvestigateHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	handler, err := buildCodeTopicsInvestigateHandler(coreserve.CodeInvestigationDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	})
	if err != nil {
		t.Fatalf("buildCodeTopicsInvestigateHandler: %v", err)
	}
	return handler
}

// codeTopicsInvestigateScriptedHandler is
// codeTopicsInvestigateHandler over a fresh scripted database,
// with the database for statement counts.
func codeTopicsInvestigateScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeTopicsInvestigateDB) {
	t.Helper()
	d := &codeTopicsInvestigateDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeTopicsInvestigateHandler(t, db), d
}

// codeTopicsInvestigateServer builds a server with the lane ON
// over handler, a live stub core, and a counting transport,
// returning the production handler. A nil handler leaves the lane
// unconfigured.
func codeTopicsInvestigateServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeTopicsInvestigateCompute(true)
	if handler != nil {
		srv.WithCodeTopicsInvestigateHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeTopicsInvestigateRequest builds one shared-key POST. The v1
// spelling is rewritten to v0 exactly as v1PrefixAliasMiddleware
// rewrites it ahead of routing, so the lane sees what production
// hands it.
func codeTopicsInvestigateRequest(target, body, accept string) *http.Request {
	target = strings.Replace(target, "/api/v1/", "/api/v0/", 1)
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveCodeTopicsInvestigate sends one shared-key POST through
// handler (the production mux for ON and OFF legs).
func serveCodeTopicsInvestigate(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, codeTopicsInvestigateRequest(target, body, accept))
	return rec
}

// codeTopicsInvestigateReferenceAnswer is what the pinned
// coreserve handler writes for body when mounted directly, with
// core's shared principal injected the way the local lane injects
// it: the reference bytes the lane must reproduce.
func codeTopicsInvestigateReferenceAnswer(t *testing.T, target, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeTopicsInvestigateScriptedHandler(t, queryErr)
	req := codeTopicsInvestigateRequest(target, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeTopicsInvestigateComputeFlagParses pins the flag forms
// and that no sibling flag (including the flow lanes' and the
// structure leaf's future flag) enables this lane.
func TestCodeTopicsInvestigateComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeTopicsInvestigateComputeEnvVar != "ESHU_API_CODE_TOPICS_INVESTIGATE_COMPUTE" {
		t.Fatalf("flag name = %q", CodeTopicsInvestigateComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeTopicsInvestigateComputeEnabled(func(key string) string {
			if key == CodeTopicsInvestigateComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, CodeFlowReachingDefComputeEnvVar, CodeFlowTaintPathComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeTopicsInvestigateComputeEnabled(only) {
			t.Errorf("%s must not enable the topics-investigate lane", sibling)
		}
	}
	t.Setenv(CodeTopicsInvestigateComputeEnvVar, "")
	if CodeTopicsInvestigateComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeTopicsInvestigateCensus is the static half of the
// zero-core claim for the topics-investigate ON lane.
func TestCodeTopicsInvestigateCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/topics/investigate", Handler: "Server.serveCodeTopicsInvestigateLocal", Credential: "shared-key"},
	})
}

// TestCodeTopicsInvestigateOnServesLocally pins the ON success
// path: byte parity with the directly mounted coreserve handler in
// both negotiated shapes, the v1 alias, one statement per call, and
// no core contact. The scripted row carries one entity evidence,
// so the reference answer is the exact ranked topic page —
// asserted here, never invented.
func TestCodeTopicsInvestigateOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeTopicsInvestigateScriptedHandler(t, nil)
	_, production, core, counter := codeTopicsInvestigateServer(t, handler, nil)
	for _, tc := range []struct {
		target, body, accept string
	}{
		{codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, ""},
		{codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, EnvelopeMIME},
		{"/api/v1/code/topics/investigate", codeTopicsInvestigateCanonicalBody, ""},
		{codeTopicsInvestigatePath, codeTopicsInvestigateQueryBody, ""},
		{codeTopicsInvestigatePath, codeTopicsInvestigateTermsBody, ""},
	} {
		want := codeTopicsInvestigateReferenceAnswer(t, tc.target, tc.body, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"count":1`) {
			t.Fatalf("%s: reference answer = %d %.200q, want a 200 page with one result", tc.target, want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeTopicsInvestigate(production, tc.target, tc.body, tc.accept)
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
	counter.AssertZero(t, "topics-investigate ON success")

	// Slash twin probe: the wave's trailing-slash pattern routes the
	// spelling to the lane, where the library mux answers its 404 —
	// byte for byte with the directly mounted handler for the same
	// spelling, with zero statements and zero core contact (the
	// #677 parity precedent).
	beforeTwin := db.queries.Load()
	wantTwin := codeTopicsInvestigateReferenceAnswer(t, codeTopicsInvestigatePath+"/", codeTopicsInvestigateCanonicalBody, "", nil)
	if wantTwin.Code != http.StatusNotFound {
		t.Fatalf("slash twin reference answer = %d %q, want the library 404", wantTwin.Code, wantTwin.Body.String())
	}
	slash := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath+"/", codeTopicsInvestigateCanonicalBody, "")
	if slash.Code != wantTwin.Code || slash.Body.String() != wantTwin.Body.String() {
		t.Errorf("slash twin = %d %q\nwant %d %q", slash.Code, slash.Body.String(), wantTwin.Code, wantTwin.Body.String())
	}
	if got := db.queries.Load() - beforeTwin; got != 0 {
		t.Errorf("slash twin: statements = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("slash twin: core hits = %d, want 0", core.hits)
	}
}

// TestCodeTopicsInvestigateWaveTerminalSelector pins the selector:
// topics/investigate takes the flag switch, and structure/inventory
// keeps the core forward even with the flag on. The slash twin
// rides the same terminal and gets the library mux's 404,
// asserted here and in TestCodeTopicsInvestigateOnServesLocally.
func TestCodeTopicsInvestigateWaveTerminalSelector(t *testing.T) {
	t.Parallel()

	handler, db := codeTopicsInvestigateScriptedHandler(t, nil)
	srv, production, core, _ := codeTopicsInvestigateServer(t, handler, nil)
	found := false
	for _, entry := range codeInvestigationWave {
		rec := httptest.NewRecorder()
		before := core.hits
		srv.codeInvestigationWaveTerminal(entry)(rec, codeTopicsInvestigateRequest(entry.Path, codeTopicsInvestigateCanonicalBody, ""))
		local := core.hits == before
		if entry.Path == codeTopicsInvestigatePath {
			found = true
			if !local || rec.Code != http.StatusOK {
				t.Errorf("%s: %d with core hits +%d, want the local answer", entry.Path, rec.Code, core.hits-before)
			}
			continue
		}
		if local {
			t.Errorf("%s %s: answered locally, want the core forward", entry.Method, entry.Path)
		}
	}
	if !found {
		t.Fatal("codeInvestigationWave no longer carries topics/investigate")
	}
	if db.queries.Load() != 1 {
		t.Errorf("statements = %d, want 1", db.queries.Load())
	}
	slash := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath+"/", codeTopicsInvestigateCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeTopicsInvestigateOffRollbackRelaysByteForByte pins the
// OFF lane and the exact rollback: flag off relays core bytes
// through the production mux (the wave still carries today's
// forward), ON answers locally with no new core hit, off again
// restores the same bytes.
func TestCodeTopicsInvestigateOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeTopicsInvestigateScriptedHandler(t, nil)
	srv, production, core, counter := codeTopicsInvestigateServer(t, handler, nil)
	srv.WithCodeTopicsInvestigateCompute(false)

	off := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeTopicsInvestigateCompute(true)
	if on := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeTopicsInvestigateCompute(false)
	back := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeTopicsInvestigateOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (dest local 503) and the
// literal-nil reader (core's own store-unavailable 503), zero core
// contact either way.
func TestCodeTopicsInvestigateOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeTopicsInvestigateServer(t, nil, nil)
	rec := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	emptyDeps := func() http.Handler {
		handler, err := buildCodeTopicsInvestigateHandler(coreserve.CodeInvestigationDeps{
			Content: coreserve.NewCodeContentReader(nil, nil),
		})
		if err != nil {
			t.Fatalf("buildCodeTopicsInvestigateHandler: %v", err)
		}
		return handler
	}()
	_, production2, core2, _ := codeTopicsInvestigateServer(t, emptyDeps, nil)
	rec = serveCodeTopicsInvestigate(production2, codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code topic investigation backend is unavailable"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q Retry-After %q, want core's permanent 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core2.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core2.hits)
	}
}

// TestCodeTopicsInvestigateOnCoreOrder pins core's answer order on
// the topics-investigate ON lane against the directly mounted
// handler's bytes: the documented name-selector 400 and the
// missing-topic 400 (prod resolves names; the dark lane has no
// Neo4j).
func TestCodeTopicsInvestigateOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"name selector", codeTopicsInvestigateNameBody},
		{"missing topic", `{}`},
	} {
		handler, _ := codeTopicsInvestigateScriptedHandler(t, nil)
		_, production, core, counter := codeTopicsInvestigateServer(t, handler, nil)
		want := codeTopicsInvestigateReferenceAnswer(t, codeTopicsInvestigatePath, tc.body, "", nil)
		rec := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath, tc.body, "")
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
