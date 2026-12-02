// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-SCAN pilot lane matrix (eshu-hq/eshu-api#311, epic
// #69): the flag, the OFF rollback, the ON routing/zero-core proof
// with a fixed-body fake, the budget-expiry 503, the DefaultTransport
// tripwire, the unconfigured 503, the untouched D6 gate matrix, and
// the telemetry. Response shape and the differential byte-parity
// proof against the pinned coreserve library mux live in
// api/supplychain_parity_test.go; the zero-core census claim
// (TestZeroCore_SupplyChainScannerClaim) lives below.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingLibrary is the fake coreserve library mux the lane matrix
// runs against: it counts calls and answers a fixed body verbatim.
type countingLibrary struct {
	calls atomic.Int64
	body  string
}

func (l *countingLibrary) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	l.calls.Add(1)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.WriteString(w, l.body)
}

func (l *countingLibrary) callCount() int64 { return l.calls.Load() }

// supplyChainServer builds a server with the lane ON over library, a
// live stub core, and a counting transport, returning the production
// handler. A nil library leaves the lane unconfigured.
func supplyChainServer(t *testing.T, library http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithSupplyChainCompute(true)
	if library != nil {
		srv.WithSupplyChainLibrary(library)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

const scannerContractTarget = "/api/v0/supply-chain/vulnerability-scanner/contract"

// supplyChainTestBudget is the short budget the expiry unit test runs
// with, mirroring the auth lane's g2TestBudget (api/auth_g2_budget_test.go).
const supplyChainTestBudget = 40 * time.Millisecond

// silentSupplyChainLibrary blocks until the lane budget ends and
// writes nothing, the way a stalled library store call would: the
// lane must answer its retryable 503, never an implicit empty 200.
type silentSupplyChainLibrary struct{}

func (silentSupplyChainLibrary) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
}

// serveScanner sends one shared-key GET with the given Accept.
func serveScanner(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestSupplyChainComputeFlagParsesLikeDeltaUnion pins the flag forms:
// "1"/"true" in any case and padding switch it on; anything else,
// including the auth and delta-union flags' own variables, leaves it
// off.
func TestSupplyChainComputeFlagParsesLikeDeltaUnion(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if SupplyChainComputeEnvVar != "ESHU_API_SUPPLY_CHAIN_COMPUTE" {
		t.Fatalf("flag name = %q", SupplyChainComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := SupplyChainComputeEnabled(func(key string) string {
			if key == SupplyChainComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	others := func(key string) string {
		if key == AuthComputeEnvVar || key == DeltaUnionComputeEnvVar {
			return "true"
		}
		return ""
	}
	if SupplyChainComputeEnabled(others) {
		t.Error("the auth and delta-union compute flags must not enable the supply-chain lane")
	}
	t.Setenv(SupplyChainComputeEnvVar, "")
	if SupplyChainComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestSupplyChainScannerOffRollbackRelaysByteForByte pins the OFF
// lane: with the flag off (the default) a shared-key call forwards to
// core and relays core bytes, even with a library wired; flipping the
// flag off again after ON restores the same bytes.
func TestSupplyChainScannerOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := supplyChainServer(t, library, nil)
	srv.WithSupplyChainCompute(false)

	off := serveScanner(handler, scannerContractTarget, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || library.callCount() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, library calls %d; want 1, 1, 0", core.hits, counter.Calls(), library.callCount())
	}

	srv.WithSupplyChainCompute(true)
	if on := serveScanner(handler, scannerContractTarget, ""); on.Code != http.StatusOK || on.Body.String() != library.body || core.hits != 1 {
		t.Fatalf("ON = %d %q with core hits %d, want a local 200 and no new core hit", on.Code, on.Body.String(), core.hits)
	}

	srv.WithSupplyChainCompute(false)
	back := serveScanner(handler, scannerContractTarget, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 {
		t.Errorf("rollback = %d %q (core hits %d), want the OFF answer again", back.Code, back.Body.String(), core.hits)
	}
}

// TestSupplyChainScannerOnRoutingAndZeroCore pins the ON lane's
// routing on every spelling the wave gate carries (v0, v1 alias,
// trailing slash, filtered query) with a fixed-body fake: each
// spelling reaches the library, nothing reaches core, and the
// native-lane telemetry rows file. The fake answers every input
// identically, so it cannot prove response shape — shape is proven
// against the real library in api/supplychain_parity_test.go.
func TestSupplyChainScannerOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := supplyChainServer(t, library, tel)

	for _, target := range []string{
		scannerContractTarget,
		"/api/v1/supply-chain/vulnerability-scanner/contract",
		scannerContractTarget + "/",
		scannerContractTarget + "?route=impact_findings",
	} {
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != library.body {
			t.Errorf("%s: %d %q, want the local 200 %q", target, rec.Code, rec.Body.String(), library.body)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Errorf("%s: Content-Type = %q", target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain scanner ON success")
	if library.callCount() != 4 {
		t.Errorf("library calls = %d, want 4", library.callCount())
	}
	snap := tel.snapshot()
	if snap.authorizer["supply_chain"][decisionAllow] != 4 {
		t.Errorf("authorizer allows = %v, want 4 for supply_chain", snap.authorizer["supply_chain"])
	}
	if snap.dispatches["supply_chain"][viaNative][outcomeLocalOK] != 4 {
		t.Errorf("dispatches = %v, want 4 native local_ok rows", snap.dispatches["supply_chain"])
	}
}

// defaultTransportTripwire stands in for http.DefaultTransport and
// fails any request the flag-ON lane serves: CoreCallCounter wraps
// only Server.httpClient, so a library-side http.DefaultClient call
// would pass that counter. Any trip is a zero-core violation.
type defaultTransportTripwire struct {
	calls atomic.Int64
}

// RoundTrip records one process-wide default-client call and refuses
// it, so a tripped proof fails fast instead of dialing anywhere.
func (t *defaultTransportTripwire) RoundTrip(req *http.Request) (*http.Response, error) {
	t.calls.Add(1)
	return nil, errors.New("supply-chain zero-core: unexpected http.DefaultClient call to " + req.URL.Host)
}

// CloseIdleConnections keeps the httptest cleanup shape: Server.Close
// calls it on whatever http.DefaultTransport holds.
func (t *defaultTransportTripwire) CloseIdleConnections() {}

// TestSupplyChainScannerOnUsesNoDefaultClient pins the full zero-core
// claim on the real library serve: with the stub DefaultTransport
// above installed, the flag-ON contract read answers the static
// contract with zero default-client calls, zero core hits, and a
// clean CoreCallCounter.
//
// Not parallel on purpose: it swaps the process-wide
// http.DefaultTransport, and Go runs every sequential test to
// completion before any parallel test resumes (see
// TestLingerServerCleanupSkipsSecondClose).
func TestSupplyChainScannerOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core, counter := supplyChainServer(t, library, nil)

	for _, accept := range []string{"", EnvelopeMIME} {
		rec := serveScanner(handler, scannerContractTarget, accept)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "eshu.vulnerability_scanner_read_contract.v1") {
			t.Fatalf("Accept %q: %d %.120q, want the local v1 scanner contract", accept, rec.Code, rec.Body.String())
		}
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0 (library-side dial would pass CoreCallCounter)", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain scanner real-library serve")
}

// TestSupplyChainScannerOnUnconfiguredLibrary503 pins the ON lane
// with no library mux attached: the permanent local 503 in both
// negotiated shapes, never a relay, zero core contact.
func TestSupplyChainScannerOnUnconfiguredLibrary503(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := supplyChainServer(t, nil, nil)
	for _, accept := range []string{"", "application/json", EnvelopeMIME} {
		rec := serveScanner(handler, scannerContractTarget, accept)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("Accept %q: status = %d Retry-After %q, want the permanent 503", accept, rec.Code, rec.Header().Get("Retry-After"))
		}
		if !strings.Contains(rec.Body.String(), "supply-chain compute is not configured") {
			t.Errorf("Accept %q: body = %q, want the unconfigured message", accept, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
	}
	counter.AssertZero(t, "supply-chain scanner ON unconfigured")
}

// TestSupplyChainScannerOnBudgetExpiryAnswersRetryable503 pins the
// expired-budget/no-write leg (review P2-2): a library that blocks
// past the tiny test budget and writes nothing gets the lane's
// retryable local 503 with Retry-After, filed as
// local_retryable_503 — never an implicit empty 200 filed as
// local_ok. It mirrors the auth lane's silent-library leg
// (TestAuthG2BudgetExpiryAnswersLaneRetryable503).
func TestSupplyChainScannerOnBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{"", "application/json", EnvelopeMIME} {
		tel := NewTelemetry(nil)
		srv, _, core, counter := supplyChainServer(t, silentSupplyChainLibrary{}, tel)
		srv.supplyChainBudget = supplyChainTestBudget

		rec := serveScanner(srv.Handler(DefaultV0Sunset), scannerContractTarget, accept)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("Accept %q: status = %d %q, want the retryable lane 503", accept, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Retry-After"); got != supplyChainBudgetRetryAfter {
			t.Errorf("Accept %q: Retry-After = %q, want %q", accept, got, supplyChainBudgetRetryAfter)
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
		if code != backendUnavailableCode || message != supplyChainBudgetMessage || reason != reasonTimeout {
			t.Errorf("Accept %q: body %q, want backend_unavailable %q reason timeout", accept, rec.Body.String(), supplyChainBudgetMessage)
		}
		if core.hits != 0 {
			t.Errorf("Accept %q: core hits = %d, want 0 (never relay)", accept, core.hits)
		}
		counter.AssertZero(t, "supply-chain scanner budget expiry")
		snap := tel.snapshot()
		if snap.dispatches["supply_chain"][viaNative][outcomeLocalRetryable] != 1 {
			t.Errorf("Accept %q: dispatches = %v, want 1 native local_retryable_503 row", accept, snap.dispatches["supply_chain"])
		}
	}
}

// TestSupplyChainScannerOnUnconfiguredOriginFailsClosed pins the
// local 503 when no core origin is configured, with zero library
// contact — the standing fail-closed rule every sibling lane keeps.
func TestSupplyChainScannerOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("", skeletonTestKey).WithSupplyChainCompute(true).WithSupplyChainLibrary(library)
	rec := serveScanner(srv.Handler(DefaultV0Sunset), scannerContractTarget, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("status = %d Retry-After %q, want the permanent 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestSupplyChainScannerOnDenyBranchShapePinned pins the unreachable
// deny branch: the D6 family 403 in both shapes with zero library
// contact and the denied telemetry rows.
func TestSupplyChainScannerOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithSupplyChainCompute(true).WithSupplyChainLibrary(library)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, scannerContractTarget)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveSupplyChainScannerLocalAs(rec, req, false)
		body, _ := io.ReadAll(rec.Result().Body)
		if rec.Code != http.StatusForbidden || !strings.Contains(string(body), d6FamilyDenyMessage) {
			t.Errorf("Accept %q: %d %q, want the family 403", accept, rec.Code, body)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	snap := tel.snapshot()
	if snap.authorizer["supply_chain"][decisionDeny] != 2 || snap.dispatches["supply_chain"][viaNative][outcomeDenied] != 2 {
		t.Errorf("deny telemetry = %v / %v", snap.authorizer, snap.dispatches)
	}
}

// TestSupplyChainScannerOnGateMatrix pins the untouched D6 gate on
// the ON lane: foreign credential classes relay explicitly to core,
// credential-less and junk-cookie callers get the dest 401, and
// neither reaches the library.
func TestSupplyChainScannerOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := supplyChainServer(t, library, nil)
	for _, header := range []map[string]string{
		{"Authorization": "Bearer [REDACTED]"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodGet, scannerContractTarget, nil)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		handler.ServeHTTP(rec, req)
		if core.hits != before+1 || rec.Body.String() != core.body {
			t.Errorf("%v: core hits +%d body %q, want an explicit relay", header, core.hits-before, rec.Body.String())
		}
	}
	for _, cookie := range []string{"", "theme=dark"} {
		req := httptest.NewRequest(http.MethodGet, scannerContractTarget, nil)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("cookie %q: %d with core hits +%d, want the dest 401", cookie, rec.Code, core.hits-before)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0 (no shared-key call)", library.callCount())
	}
}

// TestSupplyChainOnWiresScannerAndAdvisoryOnly pins the wired
// scope after L-SBOM: with the flag ON and no reader store
// behind the library (the pilot helper never sets store-ready),
// the wired store-backed routes answer the local 503 with zero
// core contact while every still-unwired D6 supply-chain route
// keeps its core forward. The store-ready matrices live in the
// per-leaf compute suites.
func TestSupplyChainOnWiresScannerAndAdvisoryOnly(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := supplyChainServer(t, library, nil)
	for _, target := range []string{
		"/api/v0/supply-chain/advisories",
		"/api/v0/supply-chain/vulnerabilities/GHSA-1234-5678-abcd",
		"/api/v0/supply-chain/impact/findings",
		"/api/v0/supply-chain/impact/inventory",
		"/api/v0/supply-chain/sbom-attestations/attachments",
	} {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusServiceUnavailable || core.hits != before {
			t.Errorf("%s: %d with core hits +%d, want the local 503 and no forward", target, rec.Code, core.hits-before)
		}
	}
	before := core.hits
	rec := serveScanner(handler, "/api/v0/supply-chain/security-alerts/reconciliations", "")
	if core.hits != before+1 || rec.Body.String() != core.body {
		t.Errorf("security-alerts/reconciliations: core hits +%d body %q, want the untouched forward", core.hits-before, rec.Body.String())
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestZeroCore_SupplyChainScannerClaim is the static half of the
// L-SCAN pilot's zero-core claim (eshu-hq/eshu-api#311): the flag-ON
// scanner-contract closure reaches no core sink for the shared-key
// class. Foreign credential classes keep their documented relay
// through the D6 gate and are not claimed.
func TestZeroCore_SupplyChainScannerClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/supply-chain/vulnerability-scanner/contract", Handler: "Server.serveSupplyChainScannerLocal", Credential: "shared-key"},
	})
}
