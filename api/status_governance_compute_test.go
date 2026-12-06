// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #286 governance lane matrix (eshu-hq/eshu-api#286,
// epic #69): the first status leaf on the W8a wave — the flag
// matrix on the single spelling behind the untouched W8a gate,
// the needsStore=true split (ON with no reader pool answers
// the dest local 503, never the library's governance 500 from
// a DB-nil mux and never a relay), the W8a gate matrix, the
// W8a deny-branch pin, and the zero-core census claim. The
// other unflipped W8a status route (#282) stays on its core
// forward. Differential byte parity against the pinned
// coreserve library mux lives in
// api/status_governance_parity_test.go; live reader-role
// parity in cmd/eshu-api/status_governance_live_test.go.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// governanceTargets is the single #286 route spelling.
var governanceTargets = []string{"/api/v0/status/governance"}

// TestStatusGovernanceOffRollbackRelaysByteForByte pins the
// OFF lane (the untouched W8a forward) and the OFF rollback
// after ON.
func TestStatusGovernanceOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := statusServer(t, library, true, nil)
	srv.WithStatusCompute(false)
	for _, target := range governanceTargets {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("OFF %s = %d %q (core hits +%d), want the relayed core 200", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	if library.callCount() != 0 || counter.Calls() != len(governanceTargets) {
		t.Fatalf("OFF: library calls %d, counter %d; want 0 and %d", library.callCount(), counter.Calls(), len(governanceTargets))
	}
	srv.WithStatusCompute(true)
	for _, target := range governanceTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 200 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithStatusCompute(false)
	for _, target := range governanceTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("rollback %s = %d %q (core hits +%d), want the OFF answer again", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestStatusGovernanceOnRoutingAndZeroCore pins ON routing
// on every spelling the wave gate carries, with zero core
// contact and the native-lane telemetry rows.
func TestStatusGovernanceOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := statusServer(t, library, true, tel)
	targets := []string{
		"/api/v0/status/governance",
		"/api/v1/status/governance",
		"/api/v0/status/governance/",
		"/api/v0/status/governance?ignored=1",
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
	counter.AssertZero(t, "status governance ON success")
	if library.callCount() != int64(len(targets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), len(targets))
	}
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalOK] != uint64(len(targets)) {
		t.Errorf("dispatches = %v, want %d native local_ok rows", snap.dispatches["status"], len(targets))
	}
}

// TestStatusGovernanceOnNoStoreAnswersLocal503 pins the
// store gate: ON with no reader pool answers the dest local
// 503 in both Accept shapes — never the library's governance
// 500 from a DB-nil mux, never a degraded env-only 200,
// never a relay, zero library contact — while the static
// list keeps serving locally.
func TestStatusGovernanceOnNoStoreAnswersLocal503(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := statusServer(t, library, false, nil)
	for _, target := range governanceTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s Accept %q: status = %d Retry-After %q, want the permanent local 503, never a 500 or env-only 200", target, accept, rec.Code, rec.Header().Get("Retry-After"))
			}
			if !strings.Contains(rec.Body.String(), "status compute is not configured") {
				t.Errorf("%s Accept %q: body = %q, want the unconfigured message", target, accept, rec.Body.String())
			}
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0 (the seam answers before the library)", library.callCount())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
	}
	counter.AssertZero(t, "status governance ON no store")
	rec := serveScanner(handler, "/api/v0/status/ingesters", "")
	if rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != 0 {
		t.Errorf("ingesters list with no store = %d %q (core hits %d), want the local 200", rec.Code, rec.Body.String(), core.hits)
	}
}

// TestStatusGovernanceOnUnconfiguredLibrary503 pins the ON
// lane with no library mux attached: the permanent local 503.
func TestStatusGovernanceOnUnconfiguredLibrary503(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := statusServer(t, nil, true, nil)
	for _, target := range governanceTargets {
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
	counter.AssertZero(t, "status governance ON unconfigured")
}

// TestStatusGovernanceOnBudgetExpiryAnswersRetryable503 pins
// the expired-budget/no-write leg on this leaf's wrapper: the
// retryable local 503 filed local_retryable_503.
func TestStatusGovernanceOnBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv, _, core, counter := statusServer(t, silentSupplyChainLibrary{}, true, tel)
	srv.statusBudget = 40 * time.Millisecond
	rec := serveScanner(srv.Handler(DefaultV0Sunset), "/api/v0/status/governance", "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != statusBudgetRetryAfter {
		t.Fatalf("status = %d Retry-After %q, want the retryable lane 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "status governance budget expiry")
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalRetryable] != 1 {
		t.Errorf("dispatches = %v, want 1 native local_retryable_503 row", snap.dispatches["status"])
	}
}

// TestStatusGovernanceOnGateMatrix pins the untouched W8a
// gate: foreign classes relay explicitly (one core hit each),
// credential-less and junk-cookie callers get the dest 401
// with zero core hits, and neither reaches the library.
func TestStatusGovernanceOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := statusServer(t, library, true, nil)
	for _, target := range governanceTargets {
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
			if core.hits != before+1 || rec.Body.String() != core.body {
				t.Errorf("%s %v: core hits +%d body %q, want an explicit relay (hits==1)", target, header, core.hits-before, rec.Body.String())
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

// TestStatusGovernanceOnDenyBranchShapePinned pins the
// unreachable deny branch: the W8a family 403 with zero
// library contact. The deny message is shared with D6
// (identical text), so this pin guards the deny shape and
// telemetry, not pair identity.
func TestStatusGovernanceOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithStatusCompute(true).WithStatusStoreReady(true).WithStatusLibrary(library)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, "/api/v0/status/governance")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveStatusGovernanceLocalAs(rec, req, false)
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

// TestStatusGovernanceOnRealLibraryNoStoreNever500s proves
// the store gate against the real pinned library: a DB-nil
// mux answers this route with its own governance 500 (the
// handler's env-only degrade is dead under the mux), so with
// the store not ready the seam must answer its local 503
// first.
func TestStatusGovernanceOnRealLibraryNoStoreNever500s(t *testing.T) {
	t.Parallel()

	library := statusGovernanceLibraryMux(t, nil)
	_, handler, core, counter := statusServer(t, library, false, nil)
	for _, target := range governanceTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s Accept %q: status = %d %q, want the dest local 503, never the library 500 or a degraded 200", target, accept, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "read failed") {
				t.Errorf("%s Accept %q: body %q is the library's read-failed shape", target, accept, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "status governance real library no store")
}

// TestStatusGovernanceOnLeavesOtherW8aStatusRoutesForwarded
// pins the held-out scope: with ESHU_API_STATUS_COMPUTE ON (all three
// W8a status leaves — #286 governance, #287 hosted-readiness, and #282
// answer-narration — now flipped), non-status W8a siblings keep their
// core forward byte for byte and file core_ok, never local_ok.
func TestStatusGovernanceOnLeavesOtherW8aStatusRoutesForwarded(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := statusServer(t, library, true, tel)
	for _, target := range []string{"/api/v0/metrics/timeseries", "/api/v0/secrets-iam/identity-trust-chains"} {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("%s: %d %q with core hits +%d, want the untouched W8a forward", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalOK] != 0 {
		t.Errorf("status dispatches = %v, want no local_ok", snap.dispatches["status"])
	}
	if snap.dispatches["metrics"][viaNative][outcomeCoreOK] != 1 || snap.dispatches["secrets_iam"][viaNative][outcomeCoreOK] != 1 {
		t.Errorf("sibling dispatches = %v, want 1 core_ok each for metrics and secrets_iam", snap.dispatches)
	}
}

// TestZeroCore_StatusGovernanceClaim is the static half of
// the #286 zero-core claim: the single spelling, shared-key
// class.
func TestZeroCore_StatusGovernanceClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/status/governance", Handler: "Server.serveStatusGovernanceLocal", Credential: "shared-key"},
	})
}
