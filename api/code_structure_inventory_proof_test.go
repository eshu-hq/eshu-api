// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-structure inventory behavioral P-READ proof (satellite
// eshu-hq/eshu-api#395, epic #69): the shared-key ON success emits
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

// TestCodeStructureInventoryProofRead is the behavioral P-READ
// proof for the structure-inventory lane: the shared-key ON success
// issues exactly one postgres content-index statement and zero core
// calls; the validation 400 issues zero statements; the deny leg is
// silent (zero statements, zero core calls). Statement counts come
// from the scripted driver the reference parity above runs on.
func TestCodeStructureInventoryProofRead(t *testing.T) {
	t.Parallel()

	handler, db := codeStructureInventoryScriptedHandler(t, nil)
	srv, production, core, counter := codeStructureInventoryServer(t, handler, nil)

	before := db.queries.Load()
	rec := serveCodeStructureInventory(production, codeStructureInventoryPath, codeStructureInventoryCanonicalBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("local success = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if got := db.queries.Load() - before; got != 1 {
		t.Errorf("local success: statements = %d, want exactly 1 postgres read", got)
	}
	if core.hits != 0 {
		t.Errorf("local success: core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "structure-inventory proof-read success")

	before = db.queries.Load()
	denied := httptest.NewRecorder()
	srv.serveCodeStructureInventoryLocalAs(denied, codeStructureInventoryRequest(codeStructureInventoryPath, codeStructureInventoryCanonicalBody, ""), false)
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

// TestCodeStructureInventoryBudgetExpiryAnswersRetryable503 pins
// the lane's own budget message: a library that returns without
// writing after the request budget expired gets the retryable 503
// carrying the structure-inventory fixed message (not a sibling
// lane's), and files local_retryable_503. An already-expired parent
// context makes the budget expire deterministically.
func TestCodeStructureInventoryBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeStructureInventoryServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeStructureInventoryRequest(codeStructureInventoryPath, codeStructureInventoryCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeStructureInventoryLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeStructureInventoryBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the structure-inventory budget message with reason timeout", body)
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

// TestCodeStructureInventoryUnconfiguredMessageText pins the
// lane's own unconfigured-503 message text (not a sibling lane's).
func TestCodeStructureInventoryUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeStructureInventoryServer(t, nil, nil)
	rec := serveCodeStructureInventory(production, codeStructureInventoryPath, codeStructureInventoryCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-structure inventory compute is not configured") {
		t.Errorf("no handler body = %q, want the structure-inventory unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeStructureInventoryDenyBranch pins the family authorizer
// deny on the structure-inventory lane: the documented investigation
// 403 with zero statements (reached only through the As seam today,
// as on the flow lanes).
func TestCodeStructureInventoryDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeStructureInventoryScriptedHandler(t, nil)
	srv, _, core, _ := codeStructureInventoryServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeStructureInventoryLocalAs(rec, codeStructureInventoryRequest(codeStructureInventoryPath, codeStructureInventoryCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeInvestigationFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}
