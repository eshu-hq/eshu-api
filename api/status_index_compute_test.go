// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #288 index lane matrix (eshu-hq/eshu-api#288, epic #69):
// the PR5 graph leaf on the D6 wave, both spellings — the flag
// matrix behind the untouched D6 gate, the needsStore+needsGraph
// split (ON without a probed reader pool or a probed graph
// answers the dest local 503 before the library, never the
// library's graph-less 200 with repository_count 0 and never a
// relay), the D6 gate matrix, the D6 deny-branch pin, and the
// zero-core claim. Differential parity and graph-neutrality live
// in api/status_index_parity_test.go; live dual-store parity in
// cmd/eshu-api/status_index_live_test.go.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// indexTargets is both #288 spellings the D6 wave carries.
var indexTargets = []string{"/api/v0/status/index", "/api/v0/index-status"}

// TestStatusIndexOffRollbackRelaysByteForByte pins the OFF lane
// (the untouched D6 forward) and the OFF rollback after ON, on
// both spellings.
func TestStatusIndexOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := statusGraphServer(t, library, true, true, nil)
	srv.WithStatusCompute(false)
	for _, target := range indexTargets {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("OFF %s = %d %q (core hits +%d), want the relayed core 200", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	if library.callCount() != 0 || counter.Calls() != len(indexTargets) {
		t.Fatalf("OFF: library calls %d, counter %d; want 0 and %d", library.callCount(), counter.Calls(), len(indexTargets))
	}
	srv.WithStatusCompute(true)
	for _, target := range indexTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 200 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithStatusCompute(false)
	for _, target := range indexTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("rollback %s = %d %q (core hits +%d), want the OFF answer again", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestStatusIndexOnRoutingAndZeroCore pins ON routing on every
// spelling the wave gate carries, with zero core contact and the
// native-lane telemetry rows.
func TestStatusIndexOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := statusGraphServer(t, library, true, true, tel)
	targets := []string{
		"/api/v0/status/index",
		"/api/v0/index-status",
		"/api/v1/status/index",
		"/api/v1/index-status",
		"/api/v0/status/index/",
		"/api/v0/index-status/",
		"/api/v0/status/index?ignored=1",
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
	counter.AssertZero(t, "status index ON success")
	if library.callCount() != int64(len(targets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), len(targets))
	}
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalOK] != uint64(len(targets)) {
		t.Errorf("dispatches = %v, want %d native local_ok rows", snap.dispatches["status"], len(targets))
	}
}

// TestStatusIndexOnReadyMatrixAnswersLocal503 pins both ready
// gates on both spellings: every not-ready combination answers
// the dest local 503 in both Accept shapes — never the library's
// graph-less 200 with repository_count 0, never its DB-nil 500,
// never a relay, zero library contact — while graph-free leaves
// keep serving from the same mux.
func TestStatusIndexOnReadyMatrixAnswersLocal503(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		storeReady bool
		graphReady bool
	}{
		{"store down graph ready", false, true},
		{"store ready graph down", true, false},
		{"store down graph down", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, counter := statusGraphServer(t, library, tc.storeReady, tc.graphReady, nil)
			for _, target := range indexTargets {
				for _, accept := range []string{"", EnvelopeMIME} {
					rec := serveScanner(handler, target, accept)
					if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
						t.Errorf("%s Accept %q: status = %d Retry-After %q, want the permanent local 503, never a degraded 200", target, accept, rec.Code, rec.Header().Get("Retry-After"))
					}
					if !strings.Contains(rec.Body.String(), "status compute is not configured") {
						t.Errorf("%s Accept %q: body = %q, want the unconfigured message", target, accept, rec.Body.String())
					}
					if strings.Contains(rec.Body.String(), `"repository_count":0`) {
						t.Errorf("%s Accept %q: body %q is the library's graph-less zero-count shape", target, accept, rec.Body.String())
					}
				}
			}
			if library.callCount() != 0 {
				t.Errorf("library calls = %d, want 0 (the seam answers before the library)", library.callCount())
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
			}
			counter.AssertZero(t, "status index ON "+tc.name)
			rec := serveScanner(handler, "/api/v0/status/ingesters", "")
			if rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != 0 {
				t.Errorf("ingesters list = %d %q (core hits %d), want the local 200", rec.Code, rec.Body.String(), core.hits)
			}
			if tc.storeReady {
				rec := serveScanner(handler, "/api/v0/status/pipeline", "")
				if rec.Code != http.StatusOK || rec.Body.String() != library.body {
					t.Errorf("pipeline with graph down = %d %q, want the local 200 (graph-free leaf)", rec.Code, rec.Body.String())
				}
			}
		})
	}
}

// TestStatusIndexOnUnconfiguredLibrary503 pins the ON lane with
// no library mux attached: the permanent local 503.
func TestStatusIndexOnUnconfiguredLibrary503(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := statusGraphServer(t, nil, true, true, nil)
	for _, target := range indexTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s Accept %q: status = %d Retry-After %q, want the permanent local 503", target, accept, rec.Code, rec.Header().Get("Retry-After"))
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
	}
	counter.AssertZero(t, "status index ON unconfigured")
}

// TestStatusIndexOnBudgetExpiryAnswersRetryable503 pins the
// expired-budget/no-write leg: the retryable local 503 filed
// local_retryable_503.
func TestStatusIndexOnBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv, _, core, counter := statusGraphServer(t, silentSupplyChainLibrary{}, true, true, tel)
	srv.statusBudget = 40 * time.Millisecond
	rec := serveScanner(srv.Handler(DefaultV0Sunset), "/api/v0/status/index", "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != statusBudgetRetryAfter {
		t.Fatalf("status = %d Retry-After %q, want the retryable lane 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "status index budget expiry")
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalRetryable] != 1 {
		t.Errorf("dispatches = %v, want 1 native local_retryable_503 row", snap.dispatches["status"])
	}
}

// TestStatusIndexOnGateMatrix pins the untouched D6 gate on both
// spellings: foreign classes relay, credential-less callers 401,
// and neither reaches the library.
func TestStatusIndexOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := statusGraphServer(t, library, true, true, nil)
	for _, target := range indexTargets {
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

// TestStatusIndexOnDenyBranchShapePinned pins the unreachable
// deny branch: the D6 family 403 with zero library contact.
func TestStatusIndexOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithStatusCompute(true).WithStatusStoreReady(true).WithStatusGraphReady(true).WithStatusLibrary(library)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, "/api/v0/status/index")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveStatusIndexLocalAs(rec, req, false)
		body, _ := io.ReadAll(rec.Result().Body)
		if rec.Code != http.StatusForbidden || !strings.Contains(string(body), d6FamilyDenyMessage) {
			t.Errorf("Accept %q: %d %q, want the D6 family 403", accept, rec.Code, body)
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

// TestZeroCore_StatusIndexClaim is the static half of the #288
// zero-core claim, both spellings.
func TestZeroCore_StatusIndexClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/status/index", Handler: "Server.serveStatusIndexLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/index-status", Handler: "Server.serveStatusIndexLocal", Credential: "shared-key"},
	})
}
