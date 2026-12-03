// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence report flag-gated lane matrix (satellite
// eshu-hq/eshu-api#382, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve report mount on the scripted store the fake file
// drives, and the unconfigured fail-closed shapes. The reference
// handler answers a one-group rollup page the ON lane must
// reproduce byte for byte, never an invented body. Gate matrix and
// core answer order ride the shared divergence local core; the
// P-READ span proof is TestCodeDivergenceReportProofRead in the
// proof file.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestCodeDivergenceReportComputeFlagParses pins the flag forms
// and that no sibling flag enables this lane.
func TestCodeDivergenceReportComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeDivergenceReportComputeEnvVar != "ESHU_API_CODE_DIVERGENCE_REPORT_COMPUTE" {
		t.Fatalf("flag name = %q", CodeDivergenceReportComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeDivergenceReportComputeEnabled(func(key string) string {
			if key == CodeDivergenceReportComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{
		CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar,
		CodeFlowReachingDefComputeEnvVar, CodeFlowTaintPathComputeEnvVar,
		"ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE",
	} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeDivergenceReportComputeEnabled(only) {
			t.Errorf("%s must not enable the divergence-report lane", sibling)
		}
	}
	t.Setenv(CodeDivergenceReportComputeEnvVar, "")
	if CodeDivergenceReportComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeDivergenceReportCensus is the static half of the
// zero-core claim for the report ON lane.
func TestCodeDivergenceReportCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/divergence/report", Handler: "Server.serveCodeDivergenceReportLocal", Credential: "shared-key"},
	})
}

// TestCodeDivergenceReportOnServesLocally pins the ON success
// path: byte parity with the directly mounted coreserve report
// handler in both negotiated shapes, the v1 alias, six statements
// per call, and no core contact.
func TestCodeDivergenceReportOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceReportScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceReportServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeDivergenceReportPath, ""},
		{codeDivergenceReportPath, EnvelopeMIME},
		{"/api/v1/code/divergence/report", ""},
	} {
		want := codeDivergenceReportReferenceAnswer(t, codeDivergenceReportCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK {
			t.Fatalf("reference answer = %d %q, want a 200 report page", want.Code, want.Body.String())
		}
		if !strings.Contains(want.Body.String(), `"top"`) {
			t.Fatalf("reference answer = %q, want a report page", want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeDivergenceReport(production, tc.target, codeDivergenceReportCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != 6 {
			t.Errorf("%s: statements = %d, want 6 (exact stats + members, renamed stats, drifted stats, wrapper stats + members)", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "report ON success")

	slash := serveCodeDivergenceReport(production, codeDivergenceReportPath+"/", codeDivergenceReportCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeDivergenceReportOffRollbackRelaysByteForByte pins the
// OFF lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeDivergenceReportOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceReportScriptedHandler(t, nil)
	srv, production, core, counter := codeDivergenceReportServer(t, handler, nil)
	srv.WithCodeDivergenceReportCompute(false)

	body := codeDivergenceReportBodies[0]
	off := serveCodeDivergenceReport(production, codeDivergenceReportPath, body, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeDivergenceReportCompute(true)
	if on := serveCodeDivergenceReport(production, codeDivergenceReportPath, codeDivergenceReportCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeDivergenceReportCompute(false)
	back := serveCodeDivergenceReport(production, codeDivergenceReportPath, body, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 6 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeDivergenceReportOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (lane local 503) and the
// literal-nil content store (core's own staying fail-closed 503),
// zero core contact either way.
func TestCodeDivergenceReportOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeDivergenceReportServer(t, nil, nil)
	rec := serveCodeDivergenceReport(production, codeDivergenceReportPath, codeDivergenceReportCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	nilHandler := newCodeDivergenceReportHandler(nil, coreserve.GraphBackendNeo4j, nil)
	if nilHandler == nil {
		t.Fatal("nil-db builder = nil, want the mounted lane")
	}
	_, production, core, _ = codeDivergenceReportServer(t, nilHandler, nil)
	rec = serveCodeDivergenceReport(production, codeDivergenceReportPath, codeDivergenceReportCanonicalBody, "")
	wantDirect := httptest.NewRecorder()
	wantReq := codeDivergenceAuthedPost(codeDivergenceReportPath, codeDivergenceReportCanonicalBody, "")
	wantReq.Header.Del("Accept")
	nilHandler.ServeHTTP(wantDirect, wantReq.WithContext(coreserve.ContextWithSharedAuthContext(wantReq.Context())))
	if rec.Code != wantDirect.Code || rec.Body.String() != wantDirect.Body.String() || rec.Header().Get("Retry-After") != wantDirect.Header().Get("Retry-After") {
		t.Errorf("nil content = %d %q Retry-After %q, want core's staying answer %d %q Retry-After %q",
			rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"),
			wantDirect.Code, wantDirect.Body.String(), wantDirect.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("nil content: core hits = %d, want 0", core.hits)
	}
}

// TestCodeDivergenceReportOnCoreOrder pins the lane against the
// directly mounted handler's bytes for the documented
// pre-store shapes: malformed JSON 400 with zero statements.
func TestCodeDivergenceReportOnCoreOrder(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceReportScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceReportServer(t, handler, nil)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed JSON", `{"repo_id":`},
		{"repo_id required", `{"top_per_kind":1}`},
	} {
		want := codeDivergenceReportReferenceAnswer(t, tc.body, "", nil)
		rec := serveCodeDivergenceReport(production, codeDivergenceReportPath, tc.body, "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if db.queries.Load() != 0 || core.hits != 0 {
			t.Errorf("%s: statements %d core hits %d, want 0 and 0", tc.name, db.queries.Load(), core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestCodeDivergenceReportNonCanonicalSelectorResolvesViaCatalog pins
// the documented non-canonical selector path: a repo name resolves
// through the content catalog to the canonical id, so the lane
// answers byte-for-byte what the directly mounted coreserve
// handler answers for the same body — which is the canonical-id
// answer — with one catalog statement ahead of the six canonical
// reads and zero core contact.
func TestCodeDivergenceReportNonCanonicalSelectorResolvesViaCatalog(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceReportScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceReportServer(t, handler, nil)

	laneBefore := db.queries.Load()
	rec := serveCodeDivergenceReport(production, codeDivergenceReportPath, codeDivergenceReportNameBody, "")
	laneDelta := db.queries.Load() - laneBefore

	if rec.Code != http.StatusOK {
		t.Fatalf("name selector = %d %q, want a 200 catalog-resolved report page", rec.Code, rec.Body.String())
	}
	want := codeDivergenceReportReferenceAnswer(t, codeDivergenceReportNameBody, "", nil)
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("name selector: %d %q, want core's answer %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	canonical := codeDivergenceReportReferenceAnswer(t, codeDivergenceReportCanonicalBody, "", nil)
	if rec.Body.String() != canonical.Body.String() {
		t.Errorf("name selector body %q, want the canonical-id answer %q", rec.Body.String(), canonical.Body.String())
	}
	if laneDelta != 7 {
		t.Errorf("name selector: statements = %d, want 7 (catalog + exact stats + members, renamed stats, drifted stats, wrapper stats + members)", laneDelta)
	}
	if core.hits != 0 {
		t.Errorf("name selector: core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "report name selector")
}

// TestCodeDivergenceReportBudgetExpiryAnswersRetryable503 pins
// the report lane's own budget message through the lane seam: a
// library that returns without writing after the request budget
// expired gets the retryable 503 carrying the report fixed
// message, and files local_retryable_503. The lane seam — not the
// test — supplies the handler, authorizer, and fixed messages. An
// already-expired parent context makes the budget expire
// deterministically.
func TestCodeDivergenceReportBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeDivergenceReportServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeDivergenceAuthedPost(codeDivergenceReportPath, codeDivergenceReportCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeDivergenceReportLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeDivergenceReportBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeDivergenceReportBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeDivergenceReportBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the report budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_divergence"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_divergence native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeDivergenceReportUnconfiguredMessageText pins the
// report lane's own unconfigured-503 message text (not a sibling
// lane's).
func TestCodeDivergenceReportUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeDivergenceReportServer(t, nil, nil)
	rec := serveCodeDivergenceReport(production, codeDivergenceReportPath, codeDivergenceReportCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-divergence report compute is not configured") {
		t.Errorf("no handler body = %q, want the report unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "code-flow") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeDivergenceReportDenyBranch pins the family authorizer
// deny on the report lane: the documented 403 with zero
// statements (reached through the lane As seam, as on the flow
// lanes — the wave gate always passes true, so the seam is the
// only driver of the false leg).
func TestCodeDivergenceReportDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceReportScriptedHandler(t, nil)
	srv, _, core, _ := codeDivergenceReportServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeDivergenceReportLocalAs(rec,
		codeDivergenceAuthedPost(codeDivergenceReportPath, codeDivergenceReportCanonicalBody, ""),
		false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeDivergenceFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}

// TestCodeDivergenceWaveTerminalUnknownPathTerminates pins the
// terminal default: a route outside the frozen wave keeps the
// terminated core forward, never a local lane.
func TestCodeDivergenceWaveTerminalUnknownPathTerminates(t *testing.T) {
	t.Parallel()

	srv, _, core, _ := codeDivergenceReportServer(t, nil, nil)
	term := srv.codeDivergenceWaveTerminal(codeDivergenceRoute{Method: "POST", Path: "/api/v0/code/divergence/unknown"})
	rec := httptest.NewRecorder()
	term.ServeHTTP(rec, codeDivergenceAuthedPost(codeDivergenceReportPath, codeDivergenceReportCanonicalBody, ""))
	if core.hits != 1 {
		t.Errorf("unknown path: core hits = %d, want the terminated forward", core.hits)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
		t.Errorf("unknown path = %d %q, want the relayed core bytes", rec.Code, rec.Body.String())
	}
}
