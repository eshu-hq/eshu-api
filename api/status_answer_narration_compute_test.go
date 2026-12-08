// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #282 answer-narration lane matrix (eshu-hq/eshu-api#282,
// epic #69): the third and final status leaf on the W8a wave — the
// flag matrix behind the untouched W8a gate, store/graph independence
// (needsStore=false, needsGraph=false when NarrationPosture is wired),
// unconfigured-library and unset-origin fail-closed 503s, budget-expiry
// retryable 503, W8a gate matrix, W8a deny-branch pin, and static
// zero-core claim. Differential parity lives in
// api/status_answer_narration_parity_test.go; boot wiring matrix in
// cmd/eshu-api/status_answer_narration_boot_test.go.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var answerNarrationTargets = []string{"/api/v0/status/answer-narration", "/api/v1/status/answer-narration"}

// TestStatusAnswerNarrationOffRollbackRelaysByteForByte (pre-P8 name)
// pins the OFF lane (the terminated local 503 with zero core contact)
// and OFF rollback after ON.
func TestStatusAnswerNarrationOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core := statusServer(t, library, false, nil)
	srv.WithStatusCompute(false)
	for _, target := range answerNarrationTargets {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) || core.hits != before {
			t.Errorf("OFF %s = %d %q (core hits +%d), want fail-closed local 503", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithStatusCompute(true)
	for _, target := range answerNarrationTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 200 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithStatusCompute(false)
	for _, target := range answerNarrationTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) || core.hits != before {
			t.Errorf("rollback %s = %d %q (core hits +%d), want fail-closed local 503", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestStatusAnswerNarrationOnRoutingAndZeroCore pins ON routing on every
// spelling the wave gate carries with storeReady=false and
// graphReady=false, zero core contact, and native-lane telemetry rows.
func TestStatusAnswerNarrationOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core := statusServer(t, library, false, tel)
	targets := []string{
		"/api/v0/status/answer-narration",
		"/api/v1/status/answer-narration",
		"/api/v0/status/answer-narration/",
		"/api/v0/status/answer-narration?ignored=1",
	}
	for _, target := range targets {
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != library.body {
			t.Errorf("%s: %d %q, want the local 200 %q", target, rec.Code, rec.Body.String(), library.body)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	if library.callCount() != int64(len(targets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), len(targets))
	}
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalOK] != uint64(len(targets)) {
		t.Errorf("dispatches = %v, want %d native local_ok rows", snap.dispatches["status"], len(targets))
	}
}

// TestStatusAnswerNarrationOnUnconfiguredLibrary503 pins the ON lane
// with no library mux attached: permanent local 503, never a relay.
func TestStatusAnswerNarrationOnUnconfiguredLibrary503(t *testing.T) {
	t.Parallel()

	_, handler, core := statusServer(t, nil, false, nil)
	for _, target := range answerNarrationTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s Accept %q: status = %d Retry-After %q, want the permanent local 503", target, accept, rec.Code, rec.Header().Get("Retry-After"))
			}
			if !strings.Contains(rec.Body.String(), "status compute is not configured") {
				t.Errorf("%s Accept %q: body = %q, want the unconfigured message", target, accept, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
	}
}

// TestStatusAnswerNarrationOriginFreeLocal200 pins the origin-free
// local lane: flag ON with the library wired answers the local 200
// with no core origin configured.
func TestStatusAnswerNarrationOriginFreeLocal200(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer(skeletonTestKey).WithStatusCompute(true).WithStatusLibrary(library)
	rec := serveScanner(srv.Handler(DefaultV0Sunset), "/api/v0/status/answer-narration", "")
	if rec.Code != http.StatusOK || rec.Body.String() != library.body {
		t.Errorf("standalone = %d %q, want local 200 without core origin", rec.Code, rec.Body.String())
	}
	if library.callCount() != 1 {
		t.Errorf("library calls = %d, want 1", library.callCount())
	}
}

// TestStatusAnswerNarrationOnBudgetExpiryAnswersRetryable503 pins the
// expired-budget/no-write leg: retryable local 503 filed local_retryable_503.
func TestStatusAnswerNarrationOnBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv, _, core := statusServer(t, silentSupplyChainLibrary{}, false, tel)
	srv.statusBudget = 40 * time.Millisecond
	rec := serveScanner(srv.Handler(DefaultV0Sunset), "/api/v0/status/answer-narration", "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != statusBudgetRetryAfter {
		t.Fatalf("status = %d Retry-After %q, want the retryable lane 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalRetryable] != 1 {
		t.Errorf("dispatches = %v, want 1 native local_retryable_503 row", snap.dispatches["status"])
	}
}

// TestStatusAnswerNarrationOnGateMatrix pins the untouched W8a gate:
// foreign classes fail closed locally (the gate 401 with zero core
// hits), credential-less and junk-cookie callers get the dest 401
// with zero core hits, and neither reaches the library.
func TestStatusAnswerNarrationOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core := statusServer(t, library, false, nil)
	for _, target := range answerNarrationTargets {
		for _, header := range []map[string]string{
			{"Authorization": "Bearer [REDACTED]"},
			{"Cookie": "eshu_session=sess_123"},
		} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			for k, v := range header {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			before := core.hits
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || core.hits != before {
				t.Errorf("foreign %s %v: %d with core hits +%d, want fail-closed 401 (hits==0)", target, header, rec.Code, core.hits-before)
			}
		}
		for _, cookie := range []string{"", "theme=dark"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			rec := httptest.NewRecorder()
			before := core.hits
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || core.hits != before {
				t.Errorf("%s cookie %q: %d with core hits +%d, want the dest 401 (hits==0)", target, cookie, rec.Code, core.hits-before)
			}
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestStatusAnswerNarrationOnDenyBranchShapePinned pins the W8a deny
// branch: 403 with zero library contact and deny telemetry.
func TestStatusAnswerNarrationOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel).WithStatusCompute(true).WithStatusLibrary(library)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, "/api/v0/status/answer-narration")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveStatusAnswerNarrationLocalAs(rec, req, false)
		body, _ := io.ReadAll(rec.Result().Body)
		if rec.Code != http.StatusForbidden || !strings.Contains(string(body), w8aFamilyDenyMessage) {
			t.Errorf("Accept %q: %d %q, want the W8a family 403", accept, rec.Code, body)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	snap := tel.snapshot()
	if snap.authorizer["status"][decisionDeny] != 2 || snap.dispatches["status"][viaNative][outcomeDenied] != 2 {
		t.Errorf("deny telemetry = %v / %v", snap.authorizer, snap.dispatches)
	}
}

// TestZeroCore_StatusAnswerNarrationClaim is the static half of the
// #282 zero-core claim: shared-key class reaches zero core forwards.
func TestZeroCore_StatusAnswerNarrationClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/status/answer-narration", Handler: "Server.serveStatusAnswerNarrationLocal", Credential: "shared-key"},
	})
}
