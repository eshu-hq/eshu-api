// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence investigate flag-gated lane matrix (satellite
// eshu-hq/eshu-api#381, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve investigate mount on the scripted store the fake file
// drives, and the unconfigured fail-closed shapes. The reference
// handler answers one addressed finding the ON lane must reproduce
// byte for byte, never an invented body. Gate matrix and core
// answer order ride the shared divergence local core; the P-READ
// span proof is TestCodeDivergenceInvestigateProofRead in the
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

// TestCodeDivergenceInvestigateComputeFlagParses pins the flag
// forms and that no sibling flag enables this lane.
func TestCodeDivergenceInvestigateComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeDivergenceInvestigateComputeEnvVar != "ESHU_API_CODE_DIVERGENCE_INVESTIGATE_COMPUTE" {
		t.Fatalf("flag name = %q", CodeDivergenceInvestigateComputeEnvVar)
	}
	if CodeDivergenceInvestigateComputeEnvVar == "ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE" {
		t.Fatal("investigate flag must be the parallel investigate literal, not the #380 findings literal")
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeDivergenceInvestigateComputeEnabled(func(key string) string {
			if key == CodeDivergenceInvestigateComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	siblings := []string{
		CodeFlowCfgSummaryComputeEnvVar,
		CodeFlowPdgSummaryComputeEnvVar,
		CodeFlowReachingDefComputeEnvVar,
		CodeFlowTaintPathComputeEnvVar,
		// The #380 findings literal has no const on this branch
		// (its lane is untouched here), so it is pinned by
		// spelling: findings must not enable investigate.
		"ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE",
	}
	for _, sibling := range siblings {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeDivergenceInvestigateComputeEnabled(only) {
			t.Errorf("%s must not enable the divergence-investigate lane", sibling)
		}
	}
	t.Setenv(CodeDivergenceInvestigateComputeEnvVar, "")
	if CodeDivergenceInvestigateComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeDivergenceInvestigateCensus is the static half of the
// zero-core claim for the investigate ON lane.
func TestCodeDivergenceInvestigateCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/divergence/investigate", Handler: "Server.serveCodeDivergenceInvestigateLocal", Credential: "shared-key"},
	})
}

// TestCodeDivergenceInvestigateOnServesLocally pins the ON
// success path: byte parity with the directly mounted coreserve
// investigate handler in both negotiated shapes, the v1 alias,
// one statement per call, and no core contact.
func TestCodeDivergenceInvestigateOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceInvestigateScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceInvestigateServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeDivergenceInvestigatePath, ""},
		{codeDivergenceInvestigatePath, EnvelopeMIME},
		{"/api/v1/code/divergence/investigate", ""},
	} {
		want := codeDivergenceInvestigateReferenceAnswer(t, codeDivergenceInvestigateCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK {
			t.Fatalf("reference answer = %d %q, want a 200 investigate page", want.Code, want.Body.String())
		}
		if !strings.Contains(want.Body.String(), `"finding"`) {
			t.Fatalf("reference answer = %q, want an addressed finding page", want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeDivergenceInvestigate(production, tc.target, codeDivergenceInvestigateCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != 1 {
			t.Errorf("%s: statements = %d, want 1 (members hydration)", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "investigate ON success")

	slash := serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath+"/", codeDivergenceInvestigateCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeDivergenceInvestigateOffRollbackRelaysByteForByte pins
// the OFF lane and the exact rollback: flag off relays core
// bytes, ON answers locally, off again restores the same bytes.
func TestCodeDivergenceInvestigateOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceInvestigateScriptedHandler(t, nil)
	srv, production, core, counter := codeDivergenceInvestigateServer(t, handler, nil)
	srv.WithCodeDivergenceInvestigateCompute(false)

	body := codeDivergenceInvestigateBodies[0]
	off := serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath, body, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}

	srv.WithCodeDivergenceInvestigateCompute(true)
	if on := serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath, codeDivergenceInvestigateCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeDivergenceInvestigateCompute(false)
	back := serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath, body, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeDivergenceInvestigateOnUnconfiguredFailsClosed pins the
// unconfigured shapes: no handler (lane local 503) and the
// literal-nil content store (core's own staying 503), zero core
// contact either way.
func TestCodeDivergenceInvestigateOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeDivergenceInvestigateServer(t, nil, nil)
	rec := serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath, codeDivergenceInvestigateCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	nilHandler, err := newCodeDivergenceInvestigateHandler(nil, coreserve.GraphBackendNeo4j, nil)
	if err != nil {
		t.Fatalf("nil-db builder: %v", err)
	}
	_, production, core, _ = codeDivergenceInvestigateServer(t, nilHandler, nil)
	rec = serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath, codeDivergenceInvestigateCanonicalBody, "")
	wantDirect := httptest.NewRecorder()
	wantReq := codeDivergenceAuthedPost(codeDivergenceInvestigatePath, codeDivergenceInvestigateCanonicalBody, "")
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

// TestCodeDivergenceInvestigateOnCoreOrder pins the lane against
// the directly mounted handler's bytes for the documented
// pre-store shapes: malformed JSON and missing required fields
// answer 400 with zero statements.
func TestCodeDivergenceInvestigateOnCoreOrder(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceInvestigateScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceInvestigateServer(t, handler, nil)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed JSON", `{"repo_id":`},
		{"repo_id required", `{"kind":"exact","fingerprint":"fp-1"}`},
		{"fingerprint required", `{"repo_id":"repo-1","kind":"exact"}`},
	} {
		want := codeDivergenceInvestigateReferenceAnswer(t, tc.body, "", nil)
		rec := serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath, tc.body, "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if db.queries.Load() != 0 || core.hits != 0 {
			t.Errorf("%s: statements %d core hits %d, want 0 and 0", tc.name, db.queries.Load(), core.hits)
		}
		counter.AssertZero(t, tc.name)
	}
}

// TestCodeDivergenceInvestigateNonCanonicalSelectorResolvesViaCatalog
// pins the documented non-canonical selector path: a repo name
// resolves through the content catalog to the canonical id, so the
// lane answers byte-for-byte what the directly mounted coreserve
// handler answers for the same body — which is the canonical-id
// answer — with one catalog statement ahead of the one canonical
// read and zero core contact.
func TestCodeDivergenceInvestigateNonCanonicalSelectorResolvesViaCatalog(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceInvestigateScriptedHandler(t, nil)
	_, production, core, counter := codeDivergenceInvestigateServer(t, handler, nil)

	laneBefore := db.queries.Load()
	rec := serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath, codeDivergenceInvestigateNameBody, "")
	laneDelta := db.queries.Load() - laneBefore

	if rec.Code != http.StatusOK {
		t.Fatalf("name selector = %d %q, want a 200 catalog-resolved investigate page", rec.Code, rec.Body.String())
	}
	want := codeDivergenceInvestigateReferenceAnswer(t, codeDivergenceInvestigateNameBody, "", nil)
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("name selector: %d %q, want core's answer %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	canonical := codeDivergenceInvestigateReferenceAnswer(t, codeDivergenceInvestigateCanonicalBody, "", nil)
	if rec.Body.String() != canonical.Body.String() {
		t.Errorf("name selector body %q, want the canonical-id answer %q", rec.Body.String(), canonical.Body.String())
	}
	if laneDelta != 2 {
		t.Errorf("name selector: statements = %d, want 2 (catalog + members hydration)", laneDelta)
	}
	if core.hits != 0 {
		t.Errorf("name selector: core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "investigate name selector")
}

// TestCodeDivergenceInvestigateBudgetExpiryAnswersRetryable503
// pins the investigate lane's own budget message: a library that
// returns without writing after the request budget expired gets
// the retryable 503 carrying the investigate fixed message, and
// files local_retryable_503. An already-expired parent context
// makes the budget expire deterministically.
func TestCodeDivergenceInvestigateBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeDivergenceInvestigateServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeDivergenceAuthedPost(codeDivergenceInvestigatePath, codeDivergenceInvestigateCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeDivergenceInvestigateLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeDivergenceInvestigateBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeDivergenceInvestigateBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeDivergenceInvestigateBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the investigate budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "divergence findings compute library") {
		t.Errorf("expiry body carries the #380 findings lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_divergence"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_divergence native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeDivergenceInvestigateUnconfiguredMessageText pins the
// investigate lane's own unconfigured-503 message text (not a
// sibling lane's).
func TestCodeDivergenceInvestigateUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeDivergenceInvestigateServer(t, nil, nil)
	rec := serveCodeDivergenceInvestigate(production, codeDivergenceInvestigatePath, codeDivergenceInvestigateCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-divergence investigate compute is not configured") {
		t.Errorf("no handler body = %q, want the investigate unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "code-flow") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") ||
		strings.Contains(rec.Body.String(), "divergence findings compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeDivergenceInvestigateDenyBranch pins the family
// authorizer deny on the investigate lane: the documented 403
// with zero statements (reached only through the As seam today,
// as on the flow lanes).
func TestCodeDivergenceInvestigateDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeDivergenceInvestigateScriptedHandler(t, nil)
	srv, _, core, _ := codeDivergenceInvestigateServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeDivergenceInvestigateLocalAs(rec, codeDivergenceAuthedPost(codeDivergenceInvestigatePath, codeDivergenceInvestigateCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeDivergenceFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", core.hits, db.queries.Load())
	}
}
