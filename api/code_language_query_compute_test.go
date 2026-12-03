// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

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
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// Code-language-query flag-gated lane matrix (satellite
// eshu-hq/eshu-api#388, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve mount on a scripted content database, and the
// unconfigured fail-closed shapes. The scripted row is one
// content_entities variable fact served as the 200 page — the
// reference handler answers it, and the ON lane asserts byte
// parity with it, never an invented body. The P-READ span proof is
// TestCodeLanguageQueryProofRead below.

// codeLanguageQueryContentBody is a valid content-only request
// naming a canonical repository id, the only selector class the
// dark lane resolves (Neo4j nil; docs/decisions/code-flow-census.md
// flow precedent). The variable entity type is pure content-backed,
// so the nil graph is never touched.
const codeLanguageQueryContentBody = `{"language":"go","entity_type":"variable","query":"Foo","repo_id":"repository:r1"}`

// codeLanguageQueryGraphBody names a graph-backed entity type over
// the same canonical id: with Neo4j nil the lane answers core's own
// "requires a graph backend" 501 with zero statements.
const codeLanguageQueryGraphBody = `{"language":"go","entity_type":"repository","query":"Foo","repo_id":"repository:r1"}`

// codeLanguageQueryDB is a database/sql connector that answers the
// content-entity search statement with one scripted variable row
// and counts statements. It lets the lane tests drive the REAL
// coreserve content reader and handler without a server. err, when
// set, fails every statement.
type codeLanguageQueryDB struct {
	queries atomic.Int32
	err     error
}

func (d *codeLanguageQueryDB) Connect(context.Context) (driver.Conn, error) {
	return codeLanguageQueryConn{d}, nil
}
func (d *codeLanguageQueryDB) Driver() driver.Driver { return codeLanguageQueryDriver{} }

type codeLanguageQueryDriver struct{}

func (codeLanguageQueryDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeLanguageQueryConn struct{ d *codeLanguageQueryDB }

func (codeLanguageQueryConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (codeLanguageQueryConn) Close() error              { return nil }
func (codeLanguageQueryConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// CheckNamedValue accepts every argument as is (core binds strings, ints, slices).
func (codeLanguageQueryConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeLanguageQueryConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
	if strings.Contains(query, "ingestion_scopes") {
		// The repository catalog read behind a non-canonical
		// selector: the scripted store catalogs nothing, so the
		// selector falls through to core's own lookup failure,
		// exactly as against an empty store.
		return &codeLanguageQueryRows{cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}}, nil
	}
	if !strings.Contains(query, "content_entities") {
		return nil, errors.New("codeLanguageQueryDB: unexpected statement")
	}
	return &codeLanguageQueryRows{cols: []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata"}, rows: [][]driver.Value{{
		"e-lang-1", "repository:r1", "a.go", "Variable", "Foo",
		int64(1), int64(2), "go", "", nil,
	}}}, nil
}

type codeLanguageQueryRows struct {
	cols []string
	rows [][]driver.Value
	pos  int
}

func (r *codeLanguageQueryRows) Columns() []string {
	return r.cols
}
func (r *codeLanguageQueryRows) Close() error { return nil }

func (r *codeLanguageQueryRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeLanguageQueryHandler mounts the real coreserve language-query
// handler over db through the lane builder: the exact handler the
// boot attaches.
func codeLanguageQueryHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	handler, err := buildCodeLanguageQueryHandler(db, nil, nil)
	if err != nil {
		t.Fatalf("buildCodeLanguageQueryHandler: %v", err)
	}
	return handler
}

// codeLanguageQueryScriptedHandler is codeLanguageQueryHandler over
// a fresh scripted content database, with the database for
// statement counts.
func codeLanguageQueryScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeLanguageQueryDB) {
	t.Helper()
	d := &codeLanguageQueryDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeLanguageQueryHandler(t, db), d
}

// codeLanguageQueryServer builds a server with the lane ON over handler,
// a live stub core, and a counting transport. A nil handler is unconfigured.
func codeLanguageQueryServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeLanguageQueryCompute(true)
	if handler != nil {
		srv.WithCodeLanguageQueryHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeLanguageQueryRequest builds one shared-key POST.
func codeLanguageQueryRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveCodeLanguageQuery sends one shared-key POST through handler.
func serveCodeLanguageQuery(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, codeLanguageQueryRequest(target, body, accept))
	return rec
}

// codeLanguageQueryReferenceAnswer is what the pinned coreserve
// language-query handler writes for body when mounted directly,
// with core's shared principal injected the way the local lane
// injects it: the reference bytes the lane must reproduce.
func codeLanguageQueryReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeLanguageQueryScriptedHandler(t, queryErr)
	req := codeLanguageQueryRequest(codeLanguageQueryPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeLanguageQueryComputeFlagParses pins the flag forms and
// that no sibling flag (including every code-flow lane's) enables
// this lane.
func TestCodeLanguageQueryComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeLanguageQueryComputeEnvVar != "ESHU_API_CODE_LANGUAGE_QUERY_COMPUTE" {
		t.Fatalf("flag name = %q", CodeLanguageQueryComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeLanguageQueryComputeEnabled(func(key string) string {
			if key == CodeLanguageQueryComputeEnvVar {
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
		if CodeLanguageQueryComputeEnabled(only) {
			t.Errorf("%s must not enable the language-query lane", sibling)
		}
	}
	t.Setenv(CodeLanguageQueryComputeEnvVar, "")
	if CodeLanguageQueryComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeLanguageQueryCensus is the static half of the zero-core
// claim for the language ON lane.
func TestCodeLanguageQueryCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/language-query", Handler: "Server.serveCodeLanguageQueryLocal", Credential: "shared-key"},
	})
}

// TestCodeLanguageQueryOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve handler in both
// negotiated shapes, the v1 alias, one statement per call, and no
// core contact. The graph-backed entity type answers core's own
// 501 with zero statements.
func TestCodeLanguageQueryOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeLanguageQueryScriptedHandler(t, nil)
	_, production, core, counter := codeLanguageQueryServer(t, handler, nil)
	for _, tc := range []struct {
		target, body, accept string
		wantStmts            int32
	}{
		{codeLanguageQueryPath, codeLanguageQueryContentBody, "", 1},
		{codeLanguageQueryPath, codeLanguageQueryContentBody, EnvelopeMIME, 1},
		{"/api/v1/code/language-query", codeLanguageQueryContentBody, "", 1},
		{codeLanguageQueryPath, codeLanguageQueryGraphBody, "", 0},
		{codeLanguageQueryPath, codeLanguageQueryGraphBody, EnvelopeMIME, 0},
	} {
		want := codeLanguageQueryReferenceAnswer(t, tc.body, tc.accept, nil)
		wantOK := want.Code == http.StatusOK ||
			(tc.body == codeLanguageQueryGraphBody && want.Code == http.StatusNotImplemented)
		if !wantOK {
			t.Fatalf("%s: reference answer = %d %q, want the 200 page or the graph-backend 501", tc.body, want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeLanguageQuery(production, tc.target, tc.body, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != tc.wantStmts {
			t.Errorf("%s: statements = %d, want %d", tc.target, got, tc.wantStmts)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "language-query ON success")

	slash := serveCodeLanguageQuery(production, codeLanguageQueryPath+"/", codeLanguageQueryContentBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeLanguageQueryOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeLanguageQueryOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeLanguageQueryScriptedHandler(t, nil)
	srv, production, core, counter := codeLanguageQueryServer(t, handler, nil)
	srv.WithCodeLanguageQueryCompute(false)

	off := serveCodeLanguageQuery(production, codeLanguageQueryPath, codeFlowParityBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeLanguageQueryCompute(true)
	if on := serveCodeLanguageQuery(production, codeLanguageQueryPath, codeLanguageQueryContentBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeLanguageQueryCompute(false)
	back := serveCodeLanguageQuery(production, codeLanguageQueryPath, codeFlowParityBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeLanguageQueryOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (dest local 503) and the
// nil-content mount (core's own unavailable shape), zero core
// contact either way.
func TestCodeLanguageQueryOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeLanguageQueryServer(t, nil, nil)
	rec := serveCodeLanguageQuery(production, codeLanguageQueryPath, codeLanguageQueryContentBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	nilHandler, err := buildCodeLanguageQueryHandler(nil, nil, nil)
	if err != nil {
		t.Fatalf("nil-content build: %v", err)
	}
	_, production, core, _ = codeLanguageQueryServer(t, nilHandler, nil)
	wantReq := codeLanguageQueryRequest(codeLanguageQueryPath, codeLanguageQueryContentBody, "")
	wantReq = wantReq.WithContext(coreserve.ContextWithSharedAuthContext(wantReq.Context()))
	want := httptest.NewRecorder()
	nilHandler.ServeHTTP(want, wantReq)
	rec = serveCodeLanguageQuery(production, codeLanguageQueryPath, codeLanguageQueryContentBody, "")
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("nil content = %d %q, want core's own shape %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	if rec.Code == http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil content = %d %q, want core's own unavailable shape, never 200 or retryable", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("nil content: core hits = %d, want 0", core.hits)
	}
}

// TestCodeLanguageQueryProofRead is the P-READ proof for the
// language ON lane: the shared-key ON success emits one
// postgresql/read span from the production connector path and
// every leg has zero core-origin calls.
func TestCodeLanguageQueryProofRead(t *testing.T) {
	t.Parallel()

	d := &codeLanguageQueryDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	handler := codeLanguageQueryHandler(t, db)

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeLanguageQueryCompute(true).
		WithCodeLanguageQueryHandler(handler)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	proofHandler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, proofHandler, counter, rec, []ProofCase{
		{
			Name: "language-query local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeLanguageQueryPath, Credential: "valid", Body: codeLanguageQueryContentBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "language-query denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeLanguageQueryPath, Credential: "missing", Body: codeLanguageQueryContentBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeLanguageQueryOnCoreOrder pins core's answer order on
// the language ON lane against the directly mounted handler's
// bytes: the documented non-canonical-selector and name-selector
// 400s (prod resolves them; the dark lane answers core's own
// lookup failure).
func TestCodeLanguageQueryOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"non-canonical selector", `{"language":"go","entity_type":"variable","query":"Foo","repo_id":"r1"}`},
		{"name selector", `{"language":"go","entity_type":"variable","query":"Foo","repo_id":"my-repo"}`},
	} {
		handler, db := codeLanguageQueryScriptedHandler(t, nil)
		_, production, core, counter := codeLanguageQueryServer(t, handler, nil)
		want := codeLanguageQueryReferenceAnswer(t, tc.body, "", nil)
		if want.Code != http.StatusBadRequest {
			t.Fatalf("%s: reference = %d %q, want core's selector 400", tc.name, want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeLanguageQuery(production, codeLanguageQueryPath, tc.body, "")
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if got := db.queries.Load() - before; got != 1 {
			t.Errorf("%s: statements = %d, want the 1 catalog read", tc.name, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestCodeLanguageQueryBudgetExpiryAnswersRetryable503 pins the
// language lane's own budget message: a library that returns
// without writing after the request budget expired gets the
// retryable 503 carrying the language-query fixed message (not a
// flow lane's), and files local_retryable_503. An already-expired
// parent context makes the budget expire deterministically.
func TestCodeLanguageQueryBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeLanguageQueryServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeLanguageQueryRequest(codeLanguageQueryPath, codeLanguageQueryContentBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeLanguageQueryLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeLanguageQueryBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the language-query budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_language"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_language native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeLanguageQueryUnconfiguredMessageText pins the language
// lane's own unconfigured-503 message text (not a sibling lane's).
func TestCodeLanguageQueryUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeLanguageQueryServer(t, nil, nil)
	rec := serveCodeLanguageQuery(production, codeLanguageQueryPath, codeLanguageQueryContentBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-language-query compute is not configured") {
		t.Errorf("no handler body = %q, want the language-query unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeLanguageQueryDenyBranch pins the family authorizer deny
// on the language lane: the documented 403 with zero statements
// (reached only through the As seam today, as on the flow lanes).
func TestCodeLanguageQueryDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeLanguageQueryScriptedHandler(t, nil)
	srv, _, core, _ := codeLanguageQueryServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeLanguageQueryLocalAs(rec, codeLanguageQueryRequest(codeLanguageQueryPath, codeLanguageQueryContentBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeLanguageFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}
