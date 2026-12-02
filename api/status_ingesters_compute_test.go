// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #289 pilot lane matrix (eshu-hq/eshu-api#289, epic #69): the
// flag matrix for the ingesters list on both spellings, the
// needsStore=false split (ON with no reader pool still serves the
// static list locally, never a relay), the untouched D6 gate matrix,
// and the zero-core census claims. Differential byte parity against
// the pinned coreserve library mux lives in
// api/status_ingesters_parity_test.go; live reader-role parity in
// cmd/eshu-api/status_ingesters_live_test.go.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// ingestersTargets are the #289 route spellings the matrix drives.
var ingestersTargets = []string{
	"/api/v0/status/ingesters",
	"/api/v0/ingesters",
}

// statusServer builds a flag-ON server over library with the store
// gate set to storeReady, a live stub core, and a counting
// transport, returning the production handler. A nil library leaves
// the lane unconfigured.
func statusServer(t testing.TB, library http.Handler, storeReady bool, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithStatusCompute(true).WithStatusStoreReady(storeReady)
	if library != nil {
		srv.WithStatusLibrary(library)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// TestStatusComputeFlagParsesLikeSiblings pins the flag forms:
// "1"/"true" in any case and padding switch it on; anything else,
// including the sibling lanes' own variables, leaves it off.
func TestStatusComputeFlagParsesLikeSiblings(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if StatusComputeEnvVar != "ESHU_API_STATUS_COMPUTE" {
		t.Fatalf("flag name = %q", StatusComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := StatusComputeEnabled(func(key string) string {
			if key == StatusComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	others := func(key string) string {
		if key == SupplyChainComputeEnvVar || key == AuthComputeEnvVar {
			return "true"
		}
		return ""
	}
	if StatusComputeEnabled(others) {
		t.Error("the supply-chain and auth compute flags must not enable the status lane")
	}
	t.Setenv(StatusComputeEnvVar, "")
	if StatusComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestStatusIngestersOffRollbackRelaysByteForByte pins the OFF lane
// per spelling and the OFF rollback after ON.
func TestStatusIngestersOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := statusServer(t, library, true, nil)
	srv.WithStatusCompute(false)
	for _, target := range ingestersTargets {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("OFF %s = %d %q (core hits +%d), want the relayed core 200", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	if library.callCount() != 0 || counter.Calls() != len(ingestersTargets) {
		t.Fatalf("OFF: library calls %d, counter %d; want 0 and %d", library.callCount(), counter.Calls(), len(ingestersTargets))
	}
	srv.WithStatusCompute(true)
	for _, target := range ingestersTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 200 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithStatusCompute(false)
	for _, target := range ingestersTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("rollback %s = %d %q (core hits +%d), want the OFF answer again", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestStatusIngestersOnRoutingAndZeroCore pins ON routing on every
// spelling the wave gate carries, with zero core contact and the
// native-lane telemetry rows.
func TestStatusIngestersOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := statusServer(t, library, true, tel)
	targets := []string{
		"/api/v0/status/ingesters",
		"/api/v1/status/ingesters",
		"/api/v0/status/ingesters/",
		"/api/v0/ingesters",
		"/api/v1/ingesters",
		"/api/v0/ingesters/",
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
	counter.AssertZero(t, "status ingesters ON success")
	if library.callCount() != int64(len(targets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), len(targets))
	}
	snap := tel.snapshot()
	if snap.dispatches["status"][viaNative][outcomeLocalOK] != uint64(len(targets)) {
		t.Errorf("dispatches = %v, want %d native local_ok rows", snap.dispatches["status"], len(targets))
	}
}

// TestStatusIngestersOnNoStoreStillServesLocally pins the pilot's
// needsStore=false split: ON with no reader pool still serves the
// static list from the DB-nil mux, never the local 503 and never a
// relay — the mirror image of the supply-chain store-backed gate.
func TestStatusIngestersOnNoStoreStillServesLocally(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := statusServer(t, library, false, nil)
	for _, target := range ingestersTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusOK || rec.Body.String() != library.body {
				t.Errorf("%s Accept %q: %d %q, want the local 200 with no store", target, accept, rec.Code, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "status ingesters ON no store")
	if library.callCount() != int64(2*len(ingestersTargets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), 2*len(ingestersTargets))
	}
}

// TestStatusIngestersOnUnconfiguredLibrary503 pins the ON lane with
// no library mux attached: the permanent local 503, never a relay.
func TestStatusIngestersOnUnconfiguredLibrary503(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := statusServer(t, nil, false, nil)
	for _, target := range ingestersTargets {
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
	counter.AssertZero(t, "status ingesters ON unconfigured")
}

// TestStatusIngestersOnBudgetExpiryAnswersRetryable503 pins the
// expired-budget/no-write leg: the retryable local 503 with
// Retry-After, filed local_retryable_503.
func TestStatusIngestersOnBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{"", EnvelopeMIME} {
		tel := NewTelemetry(nil)
		srv, _, core, counter := statusServer(t, silentSupplyChainLibrary{}, true, tel)
		srv.statusBudget = 40 * time.Millisecond

		rec := serveScanner(srv.Handler(DefaultV0Sunset), "/api/v0/status/ingesters", accept)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: status = %d %q, want the retryable lane 503", accept, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Retry-After"); got != statusBudgetRetryAfter {
			t.Errorf("Accept %q: Retry-After = %q, want %q", accept, got, statusBudgetRetryAfter)
		}
		var code, message, reason string
		if accept == EnvelopeMIME {
			var env envelope
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error == nil {
				t.Fatalf("Accept %q: body %q is not the envelope error shape: %v", accept, rec.Body.String(), err)
			}
			code, message, reason = env.Error.Code, env.Error.Message, env.Error.Details["reason"]
		} else {
			var body errorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("Accept %q: body %q is not the lane error shape: %v", accept, rec.Body.String(), err)
			}
			code, message, reason = body.ErrorCode, body.Message, body.Details["reason"]
		}
		if code != backendUnavailableCode || message != statusBudgetMessage || reason != reasonTimeout {
			t.Errorf("Accept %q: body %q, want backend_unavailable %q reason timeout", accept, rec.Body.String(), statusBudgetMessage)
		}
		if core.hits != 0 {
			t.Errorf("Accept %q: core hits = %d, want 0", accept, core.hits)
		}
		counter.AssertZero(t, "status ingesters budget expiry")
		snap := tel.snapshot()
		if snap.dispatches["status"][viaNative][outcomeLocalRetryable] != 1 {
			t.Errorf("Accept %q: dispatches = %v, want 1 native local_retryable_503 row", accept, snap.dispatches["status"])
		}
	}
}

// TestStatusIngestersOnUnconfiguredOriginFailsClosed pins the local
// 503 when no core origin is configured, with zero library contact.
func TestStatusIngestersOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("", skeletonTestKey).WithStatusCompute(true).WithStatusLibrary(library)
	rec := serveScanner(srv.Handler(DefaultV0Sunset), "/api/v0/status/ingesters", "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("status = %d Retry-After %q, want the permanent 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestStatusIngestersOnDenyBranchShapePinned pins the unreachable
// deny branch: the D6 family 403 with zero library contact.
func TestStatusIngestersOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithStatusCompute(true).WithStatusLibrary(library)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, "/api/v0/status/ingesters")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveStatusIngestersLocalAs(rec, req, false)
		body, _ := io.ReadAll(rec.Result().Body)
		if rec.Code != http.StatusForbidden || !strings.Contains(string(body), d6FamilyDenyMessage) {
			t.Errorf("Accept %q: %d %q, want the family 403", accept, rec.Code, body)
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

// TestStatusIngestersOnGateMatrix pins the untouched D6 gate:
// foreign classes relay explicitly, credential-less and junk-cookie
// callers get the dest 401, neither reaches the library.
func TestStatusIngestersOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := statusServer(t, library, true, nil)
	for _, target := range ingestersTargets {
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
				t.Errorf("%s %v: core hits +%d body %q, want an explicit relay", target, header, core.hits-before, rec.Body.String())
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
				t.Errorf("%s cookie %q: %d with core hits +%d, want the dest 401", target, cookie, rec.Code, core.hits-before)
			}
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestStatusOnWiresLandedLeavesOnly pins the wired scope after
// PR2: the ingesters list plus the three snapshot-core leaves
// (#284, #290, #293) and the three projection leaves (#283,
// #285, #294 — their local lanes are proven in their own
// suites) serve locally with the flag ON, and every other
// D6/W8a status route keeps its core forward.
func TestStatusOnWiresLandedLeavesOnly(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := statusServer(t, library, true, nil)
	for _, target := range []string{
		"/api/v0/status/operations",
		"/api/v0/status/operator-control-plane",
		"/api/v0/status/governance",
		"/api/v0/status/hosted-readiness",
		"/api/v0/status/answer-narration",
	} {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("%s: %d with core hits +%d, want the untouched forward", target, rec.Code, core.hits-before)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestZeroCore_StatusIngestersClaim is the static half of the #289
// zero-core claim: both spellings, shared-key class.
func TestZeroCore_StatusIngestersClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/status/ingesters", Handler: "Server.serveStatusIngestersLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/ingesters", Handler: "Server.serveStatusIngestersLocal", Credential: "shared-key"},
	})
}
