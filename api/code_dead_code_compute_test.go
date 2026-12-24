// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Dead-code flag-gated lane matrix (satellite
// eshu-hq/eshu-api#377, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve mount+content-reader on the scripted database, and the
// unconfigured fail-closed shapes. The scripted database answers
// every candidate-scan page with zero rows, so the reference
// handler answers the exact empty-candidates page, pinned by byte
// parity in the lane tests (plus that empty shape), never an
// invented body. Gate matrix and core answer order ride the shared
// dead-code local core the census pins; the P-READ span proof is
// TestDeadCodeProofRead below.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestDeadCodeCensus is the static half of the zero-core claim for
// the dead-code ON lane: the shared-key local handler reaches no
// core sink.
func TestDeadCodeCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/dead-code", Handler: "Server.serveDeadCodeLocal", Credential: "shared-key"},
	})
}

// TestDeadCodeOnServesLocally pins the ON success path: byte parity
// with the directly mounted coreserve dead-code handler in both
// negotiated shapes, the v1 alias, one candidate page per go label,
// and no core contact. The scripted database holds no candidates,
// so the reference answer is the exact empty-candidates page —
// asserted here, not invented.
func TestDeadCodeOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := deadCodeComputeScriptedHandler(t, nil)
	_, production, core := deadCodeComputeServer(t, handler, nil)
	wantStatements := deadCodeComputeCanonicalStatements(t)
	for _, tc := range []struct {
		target, accept string
	}{
		{deadCodeScanPath, ""},
		{deadCodeScanPath, EnvelopeMIME},
		{"/api/v1/code/dead-code", ""},
	} {
		want := deadCodeComputeReferenceAnswer(t, deadCodeComputeCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"results":[]`) {
			t.Fatalf("reference answer = %d, want a 200 empty-results page", want.Code)
		}
		before := db.queries.Load()
		rec := serveDeadCodeCompute(production, tc.target, deadCodeComputeCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := db.queries.Load() - before; got != int32(wantStatements) {
			t.Errorf("%s: statements = %d, want %d", tc.target, got, wantStatements)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}

	slash := serveDeadCodeCompute(production, deadCodeScanPath+"/", deadCodeComputeCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestDeadCodeOnUnconfiguredFailsClosed pins the unconfigured
// shapes: no handler (dest local 503) and a failing store (core's
// own fixed-message 500), zero core contact either way.
func TestDeadCodeOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core := deadCodeComputeServer(t, nil, nil)
	rec := serveDeadCodeCompute(production, deadCodeScanPath, deadCodeComputeCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	failing, _ := deadCodeComputeScriptedHandler(t, errDeadCodeComputeProbe)
	_, production, core = deadCodeComputeServer(t, failing, nil)
	rec = serveDeadCodeCompute(production, deadCodeScanPath, deadCodeComputeCanonicalBody, "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"dead-code candidate scan failed"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("failing store = %d %q Retry-After %q, want core's fixed-message 500", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("failing store: core hits = %d, want 0", core.hits)
	}
}

// TestDeadCodeOnCoreOrder pins core's answer order on the dead-code
// ON lane against the directly mounted handler's bytes: malformed
// JSON and an unsupported candidate_kind answer core's 400s before
// any statement runs.
func TestDeadCodeOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed JSON", `{"language":`},
		{"unsupported candidate_kind", `{"candidate_kind":"Module"}`},
	} {
		handler, db := deadCodeComputeScriptedHandler(t, nil)
		_, production, core := deadCodeComputeServer(t, handler, nil)
		want := deadCodeComputeReferenceAnswer(t, tc.body, "", nil)
		rec := serveDeadCodeCompute(production, deadCodeScanPath, tc.body, "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's 400 %q", tc.name, rec.Code, rec.Body.String(), want.Body.String())
		}
		if db.queries.Load() != 0 || core.hits != 0 {
			t.Errorf("%s: statements %d core hits %d, want 0 and 0", tc.name, db.queries.Load(), core.hits)
		}
	}
}

// TestDeadCodeBudgetExpiryAnswersRetryable503 pins the lane's own
// budget message through the production wrapper: a library that
// returns without writing after the request budget expired gets
// the retryable 503 carrying the dead-code fixed message, and
// files local_retryable_503. The expired-context request runs
// through the production mux (wave terminal, flag switch, lane
// wrapper), so the wrapper — not the test — supplies the handler,
// authorizer, and fixed messages. An already-expired parent
// context makes the budget expire deterministically.
func TestDeadCodeBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	_, production, core := deadCodeComputeServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := deadCodeComputeRequest(deadCodeScanPath, deadCodeComputeCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != deadCodeLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, deadCodeLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, deadCodeBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the dead-code budget message with reason timeout", body)
	}
	if got := tel.snapshot().dispatches["code_dead_code"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_dead_code native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestDeadCodeUnconfiguredMessageText pins the lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestDeadCodeUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _ := deadCodeComputeServer(t, nil, nil)
	rec := serveDeadCodeCompute(production, deadCodeScanPath, deadCodeComputeCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "dead-code compute is not configured") {
		t.Errorf("no handler body = %q, want the dead-code unconfigured message", rec.Body.String())
	}
}

// TestDeadCodeDenyBranch pins the family authorizer deny on the
// dead-code lane: the documented 403 with zero statements (reached
// through the lane wrapper's As seam, as on the investigate lane).
func TestDeadCodeDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := deadCodeComputeScriptedHandler(t, nil)
	srv, _, core := deadCodeComputeServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveDeadCodeLocalAs(rec,
		deadCodeComputeRequest(deadCodeScanPath, deadCodeComputeCanonicalBody, ""),
		false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), deadCodeFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}
