// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-flow taint-path flag-gated lane matrix (satellite
// eshu-hq/eshu-api#386, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve reader+handler on the scripted database the cfg lane
// uses, and the unconfigured fail-closed shapes. The scripted row
// is a code_dataflow_function fact, which the taint decode reads
// as no taint evidence — the reference handler answers the exact
// empty paths page, and the ON lane asserts byte parity with it
// (plus that empty-page shape), never an invented body. Gate
// matrix and core answer order ride the shared code-flow local
// core the cfg matrix pins; the P-READ span proof is
// TestCodeFlowTaintPathProofRead below.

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

// codeFlowTaintHandler mounts the real coreserve taint-path
// handler over db through core's reader constructor: the handler
// family the boot attaches.
func codeFlowTaintHandler(t *testing.T, db *sql.DB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeFlowTaintPath(mux, coreserve.CodeFlowDeps{
		CodeFlow: coreserve.NewCodeFlowReader(db),
	}); err != nil {
		t.Fatalf("MountCodeFlowTaintPath: %v", err)
	}
	return mux
}

// codeFlowTaintScriptedHandler is codeFlowTaintHandler over the
// cfg lane's scripted database (one code_dataflow_function row,
// no taint evidence), with the database for statement counts.
func codeFlowTaintScriptedHandler(t *testing.T, queryErr error) (http.Handler, *codeFlowCfgDB) {
	t.Helper()
	d := &codeFlowCfgDB{err: queryErr}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return codeFlowTaintHandler(t, db), d
}

// codeFlowTaintServer builds a server with the taint lane ON over
// handler, a live stub core, and a counting transport. A nil
// handler leaves the lane unconfigured.
func codeFlowTaintServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeFlowTaintPathCompute(true)
	if handler != nil {
		srv.WithCodeFlowTaintPathHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// codeFlowTaintReferenceAnswer is what the pinned coreserve
// taint handler writes for body when mounted directly, with
// core's shared principal injected the way the local lane injects
// it.
func codeFlowTaintReferenceAnswer(t *testing.T, body, accept string, queryErr error) *httptest.ResponseRecorder {
	t.Helper()
	handler, _ := codeFlowTaintScriptedHandler(t, queryErr)
	req := codeFlowCfgRequest(codeFlowTaintPathPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeFlowTaintPathComputeFlagParses pins the flag forms and
// that no sibling flag (including cfg-summary's and pdg-summary's)
// enables this lane.
func TestCodeFlowTaintPathComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeFlowTaintPathComputeEnvVar != "ESHU_API_CODE_FLOW_TAINT_PATH_COMPUTE" {
		t.Fatalf("flag name = %q", CodeFlowTaintPathComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeFlowTaintPathComputeEnabled(func(key string) string {
			if key == CodeFlowTaintPathComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeFlowTaintPathComputeEnabled(only) {
			t.Errorf("%s must not enable the taint-path lane", sibling)
		}
	}
	t.Setenv(CodeFlowTaintPathComputeEnvVar, "")
	if CodeFlowTaintPathComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeFlowTaintPathCensus is the static half of the zero-core
// claim for the taint ON lane.
func TestCodeFlowTaintPathCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/flow/taint-path", Handler: "Server.serveCodeFlowTaintPathLocal", Credential: "shared-key"},
	})
}

// TestCodeFlowTaintPathOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve taint handler
// in both negotiated shapes, the v1 alias, one statement per
// call, and no core contact. The scripted row carries no taint
// evidence, so the reference answer is the exact empty paths
// page — asserted here, not invented.
func TestCodeFlowTaintPathOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowTaintScriptedHandler(t, nil)
	_, production, core, counter := codeFlowTaintServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeFlowTaintPathPath, ""},
		{codeFlowTaintPathPath, EnvelopeMIME},
		{"/api/v1/code/flow/taint-path", ""},
	} {
		want := codeFlowTaintReferenceAnswer(t, codeFlowCfgCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"paths":[]`) {
			t.Fatalf("reference answer = %d %q, want a 200 empty paths page", want.Code, want.Body.String())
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
	counter.AssertZero(t, "taint-path ON success")

	slash := serveCodeFlowCfg(production, codeFlowTaintPathPath+"/", codeFlowCfgCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeFlowTaintPathOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeFlowTaintPathOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowTaintScriptedHandler(t, nil)
	srv, production, core, counter := codeFlowTaintServer(t, handler, nil)
	srv.WithCodeFlowTaintPathCompute(false)

	off := serveCodeFlowCfg(production, codeFlowTaintPathPath, codeFlowParityBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeFlowTaintPathCompute(true)
	if on := serveCodeFlowCfg(production, codeFlowTaintPathPath, codeFlowCfgCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeFlowTaintPathCompute(false)
	back := serveCodeFlowCfg(production, codeFlowTaintPathPath, codeFlowParityBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeFlowTaintPathOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (dest local 503) and the
// literal-nil reader (core's own store-unavailable 503), zero core
// contact either way.
func TestCodeFlowTaintPathOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeFlowTaintServer(t, nil, nil)
	rec := serveCodeFlowCfg(production, codeFlowTaintPathPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	nilHandler := codeFlowTaintHandler(t, nil)
	_, production, core, _ = codeFlowTaintServer(t, nilHandler, nil)
	rec = serveCodeFlowCfg(production, codeFlowTaintPathPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code-flow store is unavailable"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q Retry-After %q, want core's permanent 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core.hits)
	}
}

// TestCodeFlowTaintPathProofRead is the P-READ proof for the taint
// lane: the shared-key ON success emits one postgresql/read span
// from the production connector path and every leg has zero
// core-origin calls.
func TestCodeFlowTaintPathProofRead(t *testing.T) {
	t.Parallel()

	d := &codeFlowCfgDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := coreserve.MountCodeFlowTaintPath(mux, coreserve.CodeFlowDeps{
		CodeFlow: coreserve.NewCodeFlowReader(db),
	}); err != nil {
		t.Fatalf("MountCodeFlowTaintPath: %v", err)
	}

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeFlowTaintPathCompute(true).
		WithCodeFlowTaintPathHandler(mux)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "taint-path local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeFlowTaintPathPath, Credential: "valid", Body: codeFlowCfgCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "taint-path denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeFlowTaintPathPath, Credential: "missing", Body: codeFlowCfgCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeFlowTaintPathOnCoreOrder pins core's answer order on
// the taint ON lane against the directly mounted handler's bytes:
// the documented non-canonical-selector 400 and name-selector 400
// (prod resolves them; the dark lane has no Neo4j/Content).
func TestCodeFlowTaintPathOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"non-canonical selector", codeFlowParityBody},
		{"name selector", `{"repo_id":"my-repo"}`},
	} {
		handler, db := codeFlowTaintScriptedHandler(t, nil)
		_, production, core, counter := codeFlowTaintServer(t, handler, nil)
		want := codeFlowTaintReferenceAnswer(t, tc.body, "", nil)
		rec := serveCodeFlowCfg(production, codeFlowTaintPathPath, tc.body, "")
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

// TestCodeFlowTaintPathBudgetExpiryAnswersRetryable503 pins the
// taint lane's own budget message: a library that returns without
// writing after the request budget expired gets the retryable 503
// carrying the taint-path fixed message (not cfg's or pdg's), and
// files local_retryable_503. An already-expired parent context
// makes the budget expire deterministically.
func TestCodeFlowTaintPathBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeFlowTaintServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeFlowCfgRequest(codeFlowTaintPathPath, codeFlowCfgCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeFlowTaintPathLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeFlowTaintPathBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the taint-path budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowPdgSummaryBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_flow"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_flow native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeFlowTaintPathUnconfiguredMessageText pins the taint
// lane's own unconfigured-503 message text (not a sibling lane's).
func TestCodeFlowTaintPathUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeFlowTaintServer(t, nil, nil)
	rec := serveCodeFlowCfg(production, codeFlowTaintPathPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-flow taint-path compute is not configured") {
		t.Errorf("no handler body = %q, want the taint-path unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "pdg-summary compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeFlowTaintPathDenyBranch pins the family authorizer deny
// on the taint lane: the documented 403 with zero statements
// (reached only through the As seam today, as on cfg, pdg, and
// reaching-def).
func TestCodeFlowTaintPathDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowTaintScriptedHandler(t, nil)
	srv, _, core, _ := codeFlowTaintServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeFlowTaintPathLocalAs(rec, codeFlowCfgRequest(codeFlowTaintPathPath, codeFlowCfgCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeFlowFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}
