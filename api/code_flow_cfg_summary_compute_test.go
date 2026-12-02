// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-flow cfg-summary flag-gated lane matrix (satellite
// eshu-hq/eshu-api#383, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve reader+handler on a scripted database, core's answer
// order, the non-canonical-selector divergence, the gate matrix,
// and the wave terminal selector. The P-READ proof lives in
// api/code_flow_cfg_summary_proof_test.go.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestCodeFlowCfgSummaryComputeFlagParses pins the flag forms: "1"
// or "true" in any case and padding switch it on; anything else,
// including the sibling compute flags, leaves it off.
func TestCodeFlowCfgSummaryComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeFlowCfgSummaryComputeEnvVar != "ESHU_API_CODE_FLOW_CFG_SUMMARY_COMPUTE" {
		t.Fatalf("flag name = %q", CodeFlowCfgSummaryComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeFlowCfgSummaryComputeEnabled(func(key string) string {
			if key == CodeFlowCfgSummaryComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{AuthComputeEnvVar, DeltaUnionComputeEnvVar, CollectorFailuresQueryComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeFlowCfgSummaryComputeEnabled(only) {
			t.Errorf("%s must not enable the cfg-summary lane", sibling)
		}
	}
	t.Setenv(CodeFlowCfgSummaryComputeEnvVar, "")
	if CodeFlowCfgSummaryComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeFlowCfgSummaryOffRollbackRelaysByteForByte pins the OFF
// lane: with the flag off a shared-key call forwards to core and
// relays core bytes, with a handler wired and zero statements; ON
// answers locally; off again restores the same bytes.
func TestCodeFlowCfgSummaryOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowCfgScriptedHandler(t, nil)
	srv, production, core, counter := codeFlowCfgServer(t, handler, nil)
	srv.WithCodeFlowCfgSummaryCompute(false)

	off := serveCodeFlowCfg(production, codeFlowCfgSummaryPath, codeFlowParityBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}
	if core.lastBody != codeFlowParityBody || core.lastMethod != http.MethodPost {
		t.Errorf("OFF relay sent %s %q, want the caller's POST body", core.lastMethod, core.lastBody)
	}

	srv.WithCodeFlowCfgSummaryCompute(true)
	if on := serveCodeFlowCfg(production, codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeFlowCfgSummaryCompute(false)
	back := serveCodeFlowCfg(production, codeFlowCfgSummaryPath, codeFlowParityBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeFlowCfgSummaryCensus is the static half of the zero-core
// claim: the ON closure reaches no core sink for the shared-key
// class.
func TestCodeFlowCfgSummaryCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/flow/cfg-summary", Handler: "Server.serveCodeFlowCfgSummaryLocal", Credential: "shared-key"},
	})
}

// TestCodeFlowCfgSummaryOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve handler in both
// negotiated shapes (running core code is the parity proof), the
// v1 alias, one statement per call, and no core contact.
func TestCodeFlowCfgSummaryOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowCfgScriptedHandler(t, nil)
	_, production, core, counter := codeFlowCfgServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeFlowCfgSummaryPath, ""},
		{codeFlowCfgSummaryPath, EnvelopeMIME},
		{codeFlowCfgSummaryPath, "application/json"},
		{"/api/v1/code/flow/cfg-summary", ""},
	} {
		want := codeFlowCfgReferenceAnswer(t, codeFlowCfgCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"functions"`) {
			t.Fatalf("reference answer = %d %q, want a 200 with functions", want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeFlowCfg(production, tc.target, codeFlowCfgCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got, wantType := rec.Header().Get("Content-Type"), want.Header().Get("Content-Type"); got != wantType {
			t.Errorf("%s: Content-Type = %q, want %q", tc.target, got, wantType)
		}
		if got := db.queries.Load() - before; got != 1 {
			t.Errorf("%s: statements = %d, want 1", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "cfg-summary ON success")
	if CodeFlowCfgSummaryRequestBudget != dispatchTimeout {
		t.Errorf("budget %v, want the relay dispatch timeout %v", CodeFlowCfgSummaryRequestBudget, dispatchTimeout)
	}
}

// TestCodeFlowCfgSummaryOnCoreOrder pins core's answer order on the
// ON lane against the directly mounted handler's bytes: bad JSON
// 400, repo-required 400, the documented non-canonical-selector
// 400 (Decision 8 divergence: prod resolves it, the dark lane has
// no Neo4j/Content), the unsupported-language 200 with no
// statement, the fixed-500 store failure with no leak, and the
// nil-reader 503 in core's own bytes.
func TestCodeFlowCfgSummaryOnCoreOrder(t *testing.T) {
	t.Parallel()

	boom := errors.New("permission denied hunter2")
	for _, tc := range []struct {
		name       string
		body       string
		queryErr   error
		status     int
		statements int32
	}{
		{"bad JSON", `{"repo_id":`, nil, http.StatusBadRequest, 0},
		{"repo required", `{}`, nil, http.StatusBadRequest, 0},
		{"non-canonical selector", codeFlowParityBody, nil, http.StatusBadRequest, 0},
		{"name selector", `{"repo_id":"my-repo"}`, nil, http.StatusBadRequest, 0},
		{"unsupported language", `{"repo_id":"repository:r1","language":"cobol"}`, nil, http.StatusOK, 0},
		{"store failure", codeFlowCfgCanonicalBody, boom, http.StatusInternalServerError, 1},
	} {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			handler, db := codeFlowCfgScriptedHandler(t, tc.queryErr)
			_, production, core, counter := codeFlowCfgServer(t, handler, nil)
			want := codeFlowCfgReferenceAnswer(t, tc.body, accept, tc.queryErr)
			rec := serveCodeFlowCfg(production, codeFlowCfgSummaryPath, tc.body, accept)
			if rec.Code != tc.status || rec.Body.String() != want.Body.String() {
				t.Errorf("%s Accept %q: %d %q, want %d %q", tc.name, accept, rec.Code, rec.Body.String(), tc.status, want.Body.String())
			}
			if strings.Contains(rec.Body.String(), "hunter2") {
				t.Errorf("%s: backend text leaked: %q", tc.name, rec.Body.String())
			}
			if got := db.queries.Load(); got != tc.statements {
				t.Errorf("%s Accept %q: statements = %d, want %d", tc.name, accept, got, tc.statements)
			}
			if core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
			}
			counter.AssertZero(t, tc.name)
		}
	}

	// The non-canonical divergence names the selector, in core's text.
	handler, _ := codeFlowCfgScriptedHandler(t, nil)
	_, production, _, _ := codeFlowCfgServer(t, handler, nil)
	rec := serveCodeFlowCfg(production, codeFlowCfgSummaryPath, codeFlowParityBody, "")
	if !strings.Contains(rec.Body.String(), `did not match any indexed repository`) {
		t.Errorf("divergence body = %q, want core's selector 400", rec.Body.String())
	}

	// A lane wired with a literal-nil reader (the boot's missing-DSN
	// posture) answers core's own store-unavailable 503.
	nilHandler := codeFlowCfgHandler(t, nil)
	_, production, core, _ := codeFlowCfgServer(t, nilHandler, nil)
	rec = serveCodeFlowCfg(production, codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code-flow store is unavailable"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q Retry-After %q, want core's permanent 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core.hits)
	}
}

// TestCodeFlowCfgSummaryOnUnconfiguredFailsClosed pins the two
// unconfigured shapes: no handler attached (the dest local 503)
// and no core origin (the standing local 503), both with zero
// statements and zero core contact.
func TestCodeFlowCfgSummaryOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeFlowCfgServer(t, nil, nil)
	rec := serveCodeFlowCfg(production, codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	handler, db := codeFlowCfgScriptedHandler(t, nil)
	srv := NewServer("", skeletonTestKey).WithCodeFlowCfgSummaryCompute(true).WithCodeFlowCfgSummaryHandler(handler)
	rec = serveCodeFlowCfg(srv.Handler(DefaultV0Sunset), codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no origin = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 {
		t.Errorf("no origin: statements = %d, want 0", db.queries.Load())
	}
}

// TestCodeFlowCfgSummaryDenyBranch pins the family authorizer deny:
// the documented 403 with zero statements (the D8 hookup branch,
// reached only through the As seam today).
func TestCodeFlowCfgSummaryDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowCfgScriptedHandler(t, nil)
	srv, _, core, _ := codeFlowCfgServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeFlowCfgSummaryLocalAs(rec, codeFlowCfgRequest(codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeFlowFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}

// TestCodeFlowCfgSummaryOnGateMatrix pins the untouched wave gate
// on the ON lane: foreign credential classes relay to core,
// credential-less and junk-cookie callers get the dest 401, and
// neither reaches the store.
func TestCodeFlowCfgSummaryOnGateMatrix(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowCfgScriptedHandler(t, nil)
	_, production, core, _ := codeFlowCfgServer(t, handler, nil)
	for _, header := range []map[string]string{
		{"Authorization": "Bearer [REDACTED]"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodPost, codeFlowCfgSummaryPath, strings.NewReader(codeFlowCfgCanonicalBody))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		production.ServeHTTP(rec, req)
		if core.hits != before+1 || rec.Body.String() != core.body {
			t.Errorf("%v: core hits +%d body %q, want an explicit relay", header, core.hits-before, rec.Body.String())
		}
	}
	for _, cookie := range []string{"", "theme=dark"} {
		req := httptest.NewRequest(http.MethodPost, codeFlowCfgSummaryPath, strings.NewReader(codeFlowCfgCanonicalBody))
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		production.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("cookie %q: %d with core hits +%d, want the dest 401", cookie, rec.Code, core.hits-before)
		}
	}
	if db.queries.Load() != 0 {
		t.Errorf("statements = %d, want 0 (no shared-key call)", db.queries.Load())
	}
}

// TestCodeFlowCfgSummaryWaveTerminalSelector pins the selector:
// cfg-summary takes the flag switch, and pdg-summary,
// reaching-def, and taint-path keep the core forward even with the
// flag on. The cfg-summary slash twin rides the same terminal
// and gets the library mux's 404, exactly as core's own mux
// answers it (the supply-chain library-404 precedent).
func TestCodeFlowCfgSummaryWaveTerminalSelector(t *testing.T) {
	t.Parallel()

	handler, db := codeFlowCfgScriptedHandler(t, nil)
	srv, production, core, _ := codeFlowCfgServer(t, handler, nil)
	found := false
	for _, entry := range codeFlowWave {
		rec := httptest.NewRecorder()
		before := core.hits
		srv.codeFlowWaveTerminal(entry)(rec, codeFlowCfgRequest(entry.Path, codeFlowCfgCanonicalBody, ""))
		local := core.hits == before
		if entry.Path == codeFlowCfgSummaryPath {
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
		t.Fatal("codeFlowWave no longer carries cfg-summary")
	}
	if db.queries.Load() != 1 {
		t.Errorf("statements = %d, want 1", db.queries.Load())
	}
	slash := serveCodeFlowCfg(production, codeFlowCfgSummaryPath+"/", codeFlowCfgCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
	if srv.WithCodeFlowCfgSummaryHandler(nil).codeFlowCfgSummaryHandler != nil {
		t.Error("a nil handler must leave the lane unconfigured")
	}
}

// TestCodeFlowCfgSummaryBudgetExpiryAnswersRetryable503 pins the
// 30 s budget divergence: a library that returns without writing
// after the request budget expired gets the lane's retryable 503
// (503 + Retry-After + the fixed budget message with reason
// timeout), never an implicit empty 200, and the answer files
// local_retryable_503. An already-expired parent context makes
// the lane's WithTimeout budget expire deterministically without
// waiting out the real 30 s.
func TestCodeFlowCfgSummaryBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeFlowCfgServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeFlowCfgRequest(codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeFlowCfgSummaryLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowCfgSummaryBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowCfgSummaryBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, backendUnavailableCode) ||
		!strings.Contains(body, codeFlowCfgSummaryBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want backend_unavailable with the budget message and reason timeout", body)
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_flow"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_flow native local_retryable_503 = %d, want 1", got)
	}
	if got := snap.dispatches["code_flow"][viaNative][outcomeLocalOK]; got != 0 {
		t.Errorf("code_flow native local_ok = %d, want 0 (no filing on an implicit 200)", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}

	// A silent library whose budget has NOT expired keeps the
	// implicit empty 200 and files local_ok: the 503 above comes
	// from expiry, not from silence alone.
	rec = httptest.NewRecorder()
	srv.serveCodeFlowCfgSummaryLocalAs(rec, codeFlowCfgRequest(codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, ""), true)
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("silent in-budget = %d Retry-After %q, want the implicit 200", rec.Code, rec.Header().Get("Retry-After"))
	}
	if got := tel.snapshot().dispatches["code_flow"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_flow native local_ok after in-budget silence = %d, want 1", got)
	}
}

// TestCodeFlowCfgSummaryOnFilesLocalOutcome pins the telemetry
// filing: the ON success files local_ok on the native lane for
// the code_flow family (core latency 0 by construction of the
// local filing), never a core outcome.
func TestCodeFlowCfgSummaryOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	handler, _ := codeFlowCfgScriptedHandler(t, nil)
	_, production, _, _ := codeFlowCfgServer(t, handler, tel)
	rec := serveCodeFlowCfg(production, codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_flow"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_flow native local_ok = %d, want 1", got)
	}
	if got := snap.dispatches["code_flow"][viaNative][outcomeCoreOK]; got != 0 {
		t.Errorf("code_flow native core_ok = %d, want 0", got)
	}
}
