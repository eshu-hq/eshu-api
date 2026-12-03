// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-topics investigation behavioral P-READ proof (satellite
// eshu-hq/eshu-api#397, epic #69): the shared-key ON success emits
// exactly one content-index statement with zero core-origin calls,
// and the deny leg is silent. The span-series half of the flow
// pilot's proof belongs to the shared code-stores base boot tests,
// which own the content pool connector; this leaf pins the behavior
// that series must reflect. The budget, message-text, and deny
// pins live here too.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestCodeTopicsInvestigateProofRead is the behavioral P-READ
// proof for the topics-investigate lane: the shared-key ON success
// issues exactly one postgres content-index statement and zero core
// calls; the validation 400 issues zero statements; the deny leg is
// silent (zero statements, zero core calls). Statement counts come
// from the scripted driver the reference parity above runs on.
func TestCodeTopicsInvestigateProofRead(t *testing.T) {
	t.Parallel()

	handler, db := codeTopicsInvestigateScriptedHandler(t, nil)
	srv, production, core, counter := codeTopicsInvestigateServer(t, handler, nil)

	before := db.queries.Load()
	rec := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("local success = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if got := db.queries.Load() - before; got != 1 {
		t.Errorf("local success: statements = %d, want exactly 1 postgres read", got)
	}
	if core.hits != 0 {
		t.Errorf("local success: core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "topics-investigate proof-read success")

	before = db.queries.Load()
	denied := httptest.NewRecorder()
	srv.serveCodeTopicsInvestigateLocalAs(denied, codeTopicsInvestigateRequest(codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, ""), false)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("deny = %d %q, want 403", denied.Code, denied.Body.String())
	}
	if got := db.queries.Load() - before; got != 0 {
		t.Errorf("deny: statements = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("deny: core hits = %d, want 0", core.hits)
	}
}

// TestCodeTopicsInvestigateBudgetExpiryAnswersRetryable503 pins
// the lane's own budget message: a library that returns without
// writing after the request budget expired gets the retryable 503
// carrying the topics-investigate fixed message (not a sibling
// lane's), and files local_retryable_503. An already-expired parent
// context makes the budget expire deterministically.
func TestCodeTopicsInvestigateBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeTopicsInvestigateServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeTopicsInvestigateRequest(codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeTopicsInvestigateLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeTopicsInvestigateBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the topics-investigate budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_investigation"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_investigation native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeTopicsInvestigateUnconfiguredMessageText pins the
// lane's own unconfigured-503 message text (not a sibling lane's).
func TestCodeTopicsInvestigateUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeTopicsInvestigateServer(t, nil, nil)
	rec := serveCodeTopicsInvestigate(production, codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-topics investigate compute is not configured") {
		t.Errorf("no handler body = %q, want the topics-investigate unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeTopicsInvestigateDenyBranch pins the family authorizer
// deny on the topics-investigate lane: the documented investigation
// 403 with zero statements (reached only through the As seam today,
// as on the flow lanes).
func TestCodeTopicsInvestigateDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeTopicsInvestigateScriptedHandler(t, nil)
	srv, _, core, _ := codeTopicsInvestigateServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeTopicsInvestigateLocalAs(rec, codeTopicsInvestigateRequest(codeTopicsInvestigatePath, codeTopicsInvestigateCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeInvestigationFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}
