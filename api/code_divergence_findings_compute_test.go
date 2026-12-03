// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence findings flag-gated lane matrix (satellite
// eshu-hq/eshu-api#380, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve findings mount on the scripted store the fake file
// drives, and the unconfigured fail-closed shapes. The reference
// handler answers a one-finding page the ON lane must reproduce
// byte for byte, never an invented body. Gate matrix and core
// answer order ride the shared divergence local core; the P-READ
// span proof is TestCodeDivergenceFindingsProofRead in the proof
// file.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestCodeDivergenceFindingsComputeFlagParses pins the flag forms
// and that no sibling flag enables this lane.
func TestCodeDivergenceFindingsComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeDivergenceFindingsComputeEnvVar != "ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE" {
		t.Fatalf("flag name = %q", CodeDivergenceFindingsComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeDivergenceFindingsComputeEnabled(func(key string) string {
			if key == CodeDivergenceFindingsComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, CodeFlowReachingDefComputeEnvVar, CodeFlowTaintPathComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeDivergenceFindingsComputeEnabled(only) {
			t.Errorf("%s must not enable the divergence-findings lane", sibling)
		}
	}
	t.Setenv(CodeDivergenceFindingsComputeEnvVar, "")
	if CodeDivergenceFindingsComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeDivergenceFindingsCensus is the static half of the
// zero-core claim for the findings ON lane.
func TestCodeDivergenceFindingsCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/divergence/findings", Handler: "Server.serveCodeDivergenceFindingsLocal", Credential: "shared-key"},
	})
}

// TestCodeDivergenceFindingsOnServesLocally pins the ON success
// path: byte parity with the directly mounted coreserve findings
// handler in both negotiated shapes, the v1 alias, two statements
// per call, and no core contact.
func TestCodeDivergenceFindingsOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceFindingsScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceFindingsServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeDivergenceFindingsPath, ""},
		{codeDivergenceFindingsPath, EnvelopeMIME},
		{"/api/v1/code/divergence/findings", ""},
	} {
		want := codeDivergenceFindingsReferenceAnswer(t, codeDivergenceFindingsCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK {
			t.Fatalf("reference answer = %d %q, want a 200 findings page", want.Code, want.Body.String())
		}
		if !strings.Contains(want.Body.String(), `"findings"`) {
			t.Fatalf("reference answer = %q, want a findings page", want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeDivergenceFindings(production, tc.target, codeDivergenceFindingsCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != 2 {
			t.Errorf("%s: statements = %d, want 2 (group stats + members)", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "findings ON success")

	slash := serveCodeDivergenceFindings(production, codeDivergenceFindingsPath+"/", codeDivergenceFindingsCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeDivergenceFindingsOffRollbackRelaysByteForByte pins the
// OFF lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeDivergenceFindingsOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceFindingsScriptedHandler(t, nil)
	srv, production, core, counter := codeDivergenceFindingsServer(t, handler, nil)
	srv.WithCodeDivergenceFindingsCompute(false)

	body := codeDivergenceFindingsBodies[0]
	off := serveCodeDivergenceFindings(production, codeDivergenceFindingsPath, body, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeDivergenceFindingsCompute(true)
	if on := serveCodeDivergenceFindings(production, codeDivergenceFindingsPath, codeDivergenceFindingsCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeDivergenceFindingsCompute(false)
	back := serveCodeDivergenceFindings(production, codeDivergenceFindingsPath, body, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 2 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeDivergenceFindingsOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (lane local 503), no core origin
// (the standing local 503), and the literal-nil content store
// (core's own staying 503), zero core contact and zero statements
// every way.
func TestCodeDivergenceFindingsOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeDivergenceFindingsServer(t, nil, nil)
	rec := serveCodeDivergenceFindings(production, codeDivergenceFindingsPath, codeDivergenceFindingsCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	handler, db := codeDivergenceFindingsScriptedHandler(t, nil)
	bare := NewServer("", skeletonTestKey).WithCodeDivergenceFindingsCompute(true).WithCodeDivergenceFindingsHandler(handler)
	rec = serveCodeDivergenceFindings(bare.Handler(DefaultV0Sunset), codeDivergenceFindingsPath, codeDivergenceFindingsCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no origin = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "core origin is not configured") {
		t.Errorf("no origin body = %q, want the core-origin message", rec.Body.String())
	}
	if db.queries.Load() != 0 {
		t.Errorf("no origin: statements = %d, want 0", db.queries.Load())
	}

	nilHandler, err := newCodeDivergenceFindingsHandler(nil, coreserve.GraphBackendNeo4j, nil)
	if err != nil {
		t.Fatalf("nil-db builder: %v", err)
	}
	_, production, core, _ = codeDivergenceFindingsServer(t, nilHandler, nil)
	rec = serveCodeDivergenceFindings(production, codeDivergenceFindingsPath, codeDivergenceFindingsCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "divergence findings content index is unavailable") || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil content = %d %q Retry-After %q, want core's staying 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("nil content: core hits = %d, want 0", core.hits)
	}
}

// TestCodeDivergenceFindingsOnCoreOrder pins the lane against the
// directly mounted handler's bytes for the documented
// pre-store shapes: malformed JSON 400 with zero statements.
func TestCodeDivergenceFindingsOnCoreOrder(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceFindingsScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceFindingsServer(t, handler, nil)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed JSON", `{"repo_id":`},
		{"repo_id required", `{"kind":"exact"}`},
	} {
		want := codeDivergenceFindingsReferenceAnswer(t, tc.body, "", nil)
		rec := serveCodeDivergenceFindings(production, codeDivergenceFindingsPath, tc.body, "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if db.queries.Load() != 0 || core.hits != 0 {
			t.Errorf("%s: statements %d core hits %d, want 0 and 0", tc.name, db.queries.Load(), core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestCodeDivergenceFindingsNonCanonicalSelectorResolvesViaCatalog
// pins the documented non-canonical selector path: a repo name
// resolves through the content catalog to the canonical id, so the
// lane answers byte-for-byte what the directly mounted coreserve
// handler answers for the same body — which is the canonical-id
// answer — with one catalog statement ahead of the two canonical
// reads and zero core contact.
func TestCodeDivergenceFindingsNonCanonicalSelectorResolvesViaCatalog(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceFindingsScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceFindingsServer(t, handler, nil)

	laneBefore := db.queries.Load()
	rec := serveCodeDivergenceFindings(production, codeDivergenceFindingsPath, codeDivergenceFindingsNameBody, "")
	laneDelta := db.queries.Load() - laneBefore

	if rec.Code != http.StatusOK {
		t.Fatalf("name selector = %d %q, want a 200 catalog-resolved findings page", rec.Code, rec.Body.String())
	}
	want := codeDivergenceFindingsReferenceAnswer(t, codeDivergenceFindingsNameBody, "", nil)
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("name selector: %d %q, want core's answer %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	canonical := codeDivergenceFindingsReferenceAnswer(t, codeDivergenceFindingsCanonicalBody, "", nil)
	if rec.Body.String() != canonical.Body.String() {
		t.Errorf("name selector body %q, want the canonical-id answer %q", rec.Body.String(), canonical.Body.String())
	}
	if laneDelta != 3 {
		t.Errorf("name selector: statements = %d, want 3 (catalog + group stats + members)", laneDelta)
	}
	if core.hits != 0 {
		t.Errorf("name selector: core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "findings name selector")
}

// TestCodeDivergenceFindingsBudgetExpiryAnswersRetryable503 pins
// the findings lane's own budget message: a library that returns
// without writing after the request budget expired gets the
// retryable 503 carrying the findings fixed message, and files
// local_retryable_503. An already-expired parent context makes the
// budget expire deterministically.
func TestCodeDivergenceFindingsBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeDivergenceFindingsServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeDivergenceAuthedPost(codeDivergenceFindingsPath, codeDivergenceFindingsCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeDivergenceFindingsLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeDivergenceFindingsBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeDivergenceFindingsBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeDivergenceFindingsBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the findings budget message with reason timeout", body)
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

// TestCodeDivergenceFindingsUnconfiguredMessageText pins the
// findings lane's own unconfigured-503 message text (not a sibling
// lane's).
func TestCodeDivergenceFindingsUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeDivergenceFindingsServer(t, nil, nil)
	rec := serveCodeDivergenceFindings(production, codeDivergenceFindingsPath, codeDivergenceFindingsCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-divergence findings compute is not configured") {
		t.Errorf("no handler body = %q, want the findings unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "code-flow") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeDivergenceFindingsDenyBranch pins the family authorizer
// deny on the findings lane: the documented 403 with zero
// statements (reached only through the As seam today, as on the
// flow lanes).
func TestCodeDivergenceFindingsDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceFindingsScriptedHandler(t, nil)
	srv, _, core, _ := codeDivergenceFindingsServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeDivergenceFindingsLocalAs(rec, codeDivergenceAuthedPost(codeDivergenceFindingsPath, codeDivergenceFindingsCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeDivergenceFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}
