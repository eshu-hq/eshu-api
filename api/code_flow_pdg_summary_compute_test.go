// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-flow pdg-summary flag-gated lane matrix (satellite
// eshu-hq/eshu-api#384, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve reader+handler on the scripted database the cfg lane
// uses (the kind-parameterized read serves pdg from the same
// code_dataflow_function fact), and the unconfigured fail-closed
// shapes. Gate matrix and core answer order ride the shared
// code-flow local core the cfg matrix pins; the P-READ span proof
// is TestCodeFlowPdgSummaryProofRead below.

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// codeFlowPdgHandler mounts the real coreserve pdg-summary handler
// over db through core's reader constructor: the handler family the
// boot attaches.
func codeFlowPdgHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeFlowPdgSummary(mux, coreserve.CodeFlowDeps{
		CodeFlow: coreserve.NewCodeFlowReader(db),
	}); err != nil {
		t.Fatalf("MountCodeFlowPdgSummary: %v", err)
	}
	return mux
}

// codeFlowPdgScriptedHandler is codeFlowPdgHandler over the cfg
// lane's scripted database (one code_dataflow_function row), with
// the database for statement counts.
func codeFlowPdgScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeFlowCfgDB) {
	t.Helper()
	d := &codeFlowCfgDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeFlowPdgHandler(t, db), d
}

// codeFlowPdgServer builds a server with the pdg lane ON over
// handler, a live stub core, and a counting transport. A nil
// handler leaves the lane unconfigured.
func codeFlowPdgServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeFlowPdgSummaryCompute(true)
	if handler != nil {
		srv.WithCodeFlowPdgSummaryHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeFlowPdgReferenceAnswer is what the pinned coreserve pdg
// handler writes for body when mounted directly, with core's
// shared principal injected the way the local lane injects it.
func codeFlowPdgReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeFlowPdgScriptedHandler(t, queryErr)
	req := codeFlowCfgRequest(codeFlowPdgSummaryPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeFlowPdgSummaryComputeFlagParses pins the flag forms and
// that no sibling flag (including cfg-summary's) enables this lane.
func TestCodeFlowPdgSummaryComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeFlowPdgSummaryComputeEnvVar != "ESHU_API_CODE_FLOW_PDG_SUMMARY_COMPUTE" {
		t.Fatalf("flag name = %q", CodeFlowPdgSummaryComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeFlowPdgSummaryComputeEnabled(func(key string) string {
			if key == CodeFlowPdgSummaryComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeFlowPdgSummaryComputeEnabled(only) {
			t.Errorf("%s must not enable the pdg-summary lane", sibling)
		}
	}
	t.Setenv(CodeFlowPdgSummaryComputeEnvVar, "")
	if CodeFlowPdgSummaryComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeFlowPdgSummaryCensus is the static half of the zero-core
// claim for the pdg ON lane.
func TestCodeFlowPdgSummaryCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/flow/pdg-summary", Handler: "Server.serveCodeFlowPdgSummaryLocal", Credential: "shared-key"},
	})
}

// TestCodeFlowPdgSummaryOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve pdg handler in
// both negotiated shapes, the v1 alias, one statement per call,
// and no core contact.
func TestCodeFlowPdgSummaryOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowPdgScriptedHandler(t, nil)
	_, production, core, counter := codeFlowPdgServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeFlowPdgSummaryPath, ""},
		{codeFlowPdgSummaryPath, EnvelopeMIME},
		{"/api/v1/code/flow/pdg-summary", ""},
	} {
		want := codeFlowPdgReferenceAnswer(t, codeFlowCfgCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"summaries"`) {
			t.Fatalf("reference answer = %d %q, want a 200 with summaries", want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeFlowCfg(production, tc.target, codeFlowCfgCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != 1 {
			t.Errorf("%s: statements = %d, want 1", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "pdg-summary ON success")

	slash := serveCodeFlowCfg(production, codeFlowPdgSummaryPath+"/", codeFlowCfgCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeFlowPdgSummaryOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeFlowPdgSummaryOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowPdgScriptedHandler(t, nil)
	srv, production, core, counter := codeFlowPdgServer(t, handler, nil)
	srv.WithCodeFlowPdgSummaryCompute(false)

	off := serveCodeFlowCfg(production, codeFlowPdgSummaryPath, codeFlowParityBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeFlowPdgSummaryCompute(true)
	if on := serveCodeFlowCfg(production, codeFlowPdgSummaryPath, codeFlowCfgCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeFlowPdgSummaryCompute(false)
	back := serveCodeFlowCfg(production, codeFlowPdgSummaryPath, codeFlowParityBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeFlowPdgSummaryOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (dest local 503) and the
// literal-nil reader (core's own store-unavailable 503), zero core
// contact either way.
func TestCodeFlowPdgSummaryOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeFlowPdgServer(t, nil, nil)
	rec := serveCodeFlowCfg(production, codeFlowPdgSummaryPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	nilHandler := codeFlowPdgHandler(t, nil)
	_, production, core, _ = codeFlowPdgServer(t, nilHandler, nil)
	rec = serveCodeFlowCfg(production, codeFlowPdgSummaryPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code-flow store is unavailable"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q Retry-After %q, want core's permanent 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core.hits)
	}
}

// TestCodeFlowPdgSummaryProofRead is the P-READ proof for the pdg
// lane: the shared-key ON success emits one postgresql/read span
// from the production connector path and every leg has zero
// core-origin calls.
func TestCodeFlowPdgSummaryProofRead(t *testing.T) {
	t.Parallel()

	d := &codeFlowCfgDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := coreserve.MountCodeFlowPdgSummary(mux, coreserve.CodeFlowDeps{
		CodeFlow: coreserve.NewCodeFlowReader(db),
	}); err != nil {
		t.Fatalf("MountCodeFlowPdgSummary: %v", err)
	}

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeFlowPdgSummaryCompute(true).
		WithCodeFlowPdgSummaryHandler(mux)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "pdg-summary local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeFlowPdgSummaryPath, Credential: "valid", Body: codeFlowCfgCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "pdg-summary denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeFlowPdgSummaryPath, Credential: "missing", Body: codeFlowCfgCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeFlowPdgSummaryDenyBranch pins the family authorizer
// deny on the pdg lane: the documented 403 with zero statements
// (reached only through the As seam today, as on cfg).
func TestCodeFlowPdgSummaryDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowPdgScriptedHandler(t, nil)
	srv, _, core, _ := codeFlowPdgServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeFlowPdgSummaryLocalAs(rec, codeFlowCfgRequest(codeFlowPdgSummaryPath, codeFlowCfgCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeFlowFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}

// TestCodeFlowPdgSummaryOnCoreOrder pins core's answer order on
// the pdg ON lane against the directly mounted handler's bytes:
// the documented non-canonical-selector 400 and name-selector 400
// (prod resolves them; the dark lane has no Neo4j/Content).
func TestCodeFlowPdgSummaryOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"non-canonical selector", codeFlowParityBody},
		{"name selector", `{"repo_id":"my-repo"}`},
	} {
		handler, db := codeFlowPdgScriptedHandler(t, nil)
		_, production, core, counter := codeFlowPdgServer(t, handler, nil)
		want := codeFlowPdgReferenceAnswer(t, tc.body, "", nil)
		rec := serveCodeFlowCfg(production, codeFlowPdgSummaryPath, tc.body, "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `did not match any indexed repository`) {
			t.Errorf("%s: body = %q, want core's selector 400", tc.name, rec.Body.String())
		}
		if db.queries.Load() != 0 || core.hits != 0 {
			t.Errorf("%s: statements %d core hits %d, want 0 and 0", tc.name, db.queries.Load(), core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestCodeFlowPdgSummaryBudgetExpiryAnswersRetryable503 pins the
// pdg lane's own budget message: a library that returns without
// writing after the request budget expired gets the retryable 503
// carrying the pdg fixed message (not cfg's), and files
// local_retryable_503. An already-expired parent context makes
// the budget expire deterministically.
func TestCodeFlowPdgSummaryBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeFlowPdgServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeFlowCfgRequest(codeFlowPdgSummaryPath, codeFlowCfgCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeFlowPdgSummaryLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeFlowPdgSummaryBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the pdg budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) {
		t.Errorf("expiry body carries the cfg budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_flow"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_flow native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeFlowPdgSummaryUnconfiguredMessageText pins the pdg
// lane's own unconfigured-503 message text (not cfg's).
func TestCodeFlowPdgSummaryUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeFlowPdgServer(t, nil, nil)
	rec := serveCodeFlowCfg(production, codeFlowPdgSummaryPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-flow pdg-summary compute is not configured") {
		t.Errorf("no handler body = %q, want the pdg unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") {
		t.Errorf("no handler body carries the cfg message: %q", rec.Body.String())
	}
}
