// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-secrets lane gate matrix, wave selector, budget, and
// telemetry filing (satellite eshu-hq/eshu-api#394): the second
// half of the flag-gated matrix in
// api/code_secrets_compute_test.go, split to the file-size cap.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestCodeSecretsOnGateMatrix pins the untouched wave gate on the
// ON lane: foreign credential classes relay to core,
// credential-less and junk-cookie callers get the dest 401, and
// neither reaches the store.
func TestCodeSecretsOnGateMatrix(t *testing.T) {
	t.Parallel()

	handler, db := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	_, production, core := codeSecretsServer(t, handler, nil)
	for _, header := range []map[string]string{
		{"Authorization": "Bearer [REDACTED]"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodPost, codeSecretsPath, strings.NewReader(codeSecretsCanonicalBody))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		production.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("foreign %v: %d with core hits +%d, want fail-closed 401 (hits==0)", header, rec.Code, core.hits-before)
		}
	}
	for _, cookie := range []string{"", "theme=dark"} {
		req := httptest.NewRequest(http.MethodPost, codeSecretsPath, strings.NewReader(codeSecretsCanonicalBody))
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

// TestCodeSecretsWaveTerminalSelector pins the selector: the
// secrets entry takes the flag switch, the slash twin rides the
// same terminal and gets the library mux's 404, exactly as core's
// own mux answers it.
func TestCodeSecretsWaveTerminalSelector(t *testing.T) {
	t.Parallel()

	handler, db := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	srv, production, core := codeSecretsServer(t, handler, nil)
	found := false
	for _, entry := range codeSecretsWave {
		rec := httptest.NewRecorder()
		before := core.hits
		srv.serveCodeSecretsRouted(rec, codeSecretsRequest(entry.Path, codeSecretsCanonicalBody, ""))
		local := core.hits == before
		if entry.Path == codeSecretsPath {
			found = true
			if !local || rec.Code != http.StatusOK {
				t.Errorf("%s: %d with core hits +%d, want the local answer", entry.Path, rec.Code, core.hits-before)
				continue
			}
			if got := db.queries.Load(); got != 3 {
				t.Errorf("%s: statements = %d, want 3", entry.Path, got)
			}
			continue
		}
		if local {
			t.Errorf("%s %s: answered locally, want the core forward", entry.Method, entry.Path)
		}
	}
	if !found {
		t.Fatal("codeSecretsWave no longer carries secrets/investigate")
	}
	slash := serveCodeSecrets(production, codeSecretsPath+"/", codeSecretsCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
	if srv.WithCodeSecretsHandler(nil).codeSecretsHandler != nil {
		t.Error("a nil handler must leave the lane unconfigured")
	}
}

// TestCodeSecretsBudgetExpiryAnswersRetryable503 pins the 30 s
// budget divergence: a library that returns without writing after
// the request budget expired gets the lane's retryable 503 (503 +
// Retry-After + the fixed budget message with reason timeout),
// never an implicit empty 200, and the answer files
// local_retryable_503. An already-expired parent context makes
// the lane's WithTimeout budget expire deterministically without
// waiting out the real 30 s.
func TestCodeSecretsBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core := codeSecretsServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeSecretsRequest(codeSecretsPath, codeSecretsCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeSecretsLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, backendUnavailableCode) ||
		!strings.Contains(body, codeSecretsBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want backend_unavailable with the budget message and reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_secrets"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_secrets native local_retryable_503 = %d, want 1", got)
	}
	if got := snap.dispatches["code_secrets"][viaNative][outcomeLocalOK]; got != 0 {
		t.Errorf("code_secrets native local_ok = %d, want 0 (no filing on an implicit 200)", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}

	// A silent library whose budget has NOT expired keeps the
	// implicit empty 200 and files local_ok: the 503 above comes
	// from expiry, not from silence alone.
	rec = httptest.NewRecorder()
	srv.serveCodeSecretsLocalAs(rec, codeSecretsRequest(codeSecretsPath, codeSecretsCanonicalBody, ""), true)
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("silent in-budget = %d Retry-After %q, want the implicit 200", rec.Code, rec.Header().Get("Retry-After"))
	}
	if got := tel.snapshot().dispatches["code_secrets"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_secrets native local_ok after in-budget silence = %d, want 1", got)
	}
}

// TestCodeSecretsOnFilesLocalOutcome pins the telemetry filing:
// the ON success files local_ok on the native lane for the
// code_secrets family (core latency 0 by construction of the
// local filing), never a core outcome.
func TestCodeSecretsOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	handler, _ := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	_, production, _ := codeSecretsServer(t, handler, tel)
	rec := serveCodeSecrets(production, codeSecretsPath, codeSecretsCanonicalBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_secrets"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_secrets native local_ok = %d, want 1", got)
	}
	if got := snap.dispatches["code_secrets"][viaNative][outcomeCoreOK]; got != 0 {
		t.Errorf("code_secrets native core_ok = %d, want 0", got)
	}
}

// TestCodeSecretsForeignCredentialWithoutUnifiedAuthAnswers401 pins the
// explicit-relay fail-closed leg: a foreign credential class with
// no core origin configured answers the dest local 503 (never a
// forward, never an invented core failure).
func TestCodeSecretsForeignCredentialWithoutUnifiedAuthAnswers401(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey).WithTelemetry(NewTelemetry(nil)).WithCodeSecretsCompute(true)
	production := srv.Handler(DefaultV0Sunset)
	req := httptest.NewRequest(http.MethodPost, codeSecretsPath, strings.NewReader(codeSecretsCanonicalBody))
	req.Header.Set("Authorization", "Bearer scoped-token-123")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("foreign credential without unified auth = %d %q, want 401", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"reason":"authentication_required"`) {
		t.Errorf("body = %q, want authentication_required", rec.Body.String())
	}
}

// TestCodeSecretsUnconfiguredMessageText pins the lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestCodeSecretsUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _ := codeSecretsServer(t, nil, nil)
	rec := serveCodeSecrets(production, codeSecretsPath, codeSecretsCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code secrets compute is not configured") {
		t.Errorf("no handler body = %q, want the secrets unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "code-flow taint-path compute is not configured") ||
		strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}
