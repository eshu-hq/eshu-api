// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-ADV lane matrix (eshu-hq/eshu-api#295, #296, #310,
// epic #69): the flag matrix per advisory route, the store-ready gate
// (ON with no reader pool answers the dest local 503, never the
// library's own store-down 500 and never a relay, while the static
// scanner route keeps serving locally), the untouched D6 gate matrix,
// and the zero-core census claims. Differential byte parity against
// the pinned coreserve library mux lives in
// api/supplychain_advisory_parity_test.go; live reader-role parity in
// cmd/eshu-api/supplychain_advisory_live_test.go.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Advisory route spellings the L-ADV matrix drives.
var advisoryTargets = []string{
	"/api/v0/supply-chain/advisories",
	"/api/v0/supply-chain/advisories/evidence",
	"/api/v0/supply-chain/vulnerabilities/GHSA-1234-5678-abcd",
}

// advisoryServer builds a flag-ON server over library with the store
// gate set to storeReady, a live stub core, and a counting transport,
// returning the production handler. A nil library leaves the lane
// unconfigured.
func advisoryServer(t *testing.T, library http.Handler, storeReady bool, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithSupplyChainCompute(true).WithSupplyChainStoreReady(storeReady)
	if library != nil {
		srv.WithSupplyChainLibrary(library)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// TestSupplyChainAdvisoryOffRollbackRelaysByteForByte pins the OFF
// lane per route: with the flag off a shared-key call forwards to
// core and relays core bytes, even with a store-ready library wired;
// flipping off after ON restores the same bytes.
func TestSupplyChainAdvisoryOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := advisoryServer(t, library, true, nil)
	srv.WithSupplyChainCompute(false)

	for _, target := range advisoryTargets {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("OFF %s = %d %q (core hits +%d), want the relayed core 200", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	if library.callCount() != 0 || counter.Calls() != len(advisoryTargets) {
		t.Fatalf("OFF: library calls %d, counter %d; want 0 and %d", library.callCount(), counter.Calls(), len(advisoryTargets))
	}

	srv.WithSupplyChainCompute(true)
	for _, target := range advisoryTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 200 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}

	srv.WithSupplyChainCompute(false)
	for _, target := range advisoryTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("rollback %s = %d %q (core hits +%d), want the OFF answer again", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestSupplyChainAdvisoryOnRoutingAndZeroCore pins the ON store-ready
// lane's routing on every spelling the wave gate carries (v0, v1
// alias, trailing slash, filtered query) with a fixed-body fake:
// each spelling reaches the library, nothing reaches core, and the
// native-lane telemetry rows file. Response shape is proven against
// the real library in api/supplychain_advisory_parity_test.go.
func TestSupplyChainAdvisoryOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := advisoryServer(t, library, true, tel)

	targets := []string{
		"/api/v0/supply-chain/advisories",
		"/api/v1/supply-chain/advisories",
		"/api/v0/supply-chain/advisories/",
		"/api/v0/supply-chain/advisories?limit=5",
		"/api/v0/supply-chain/advisories/evidence",
		"/api/v0/supply-chain/advisories/evidence/",
		"/api/v0/supply-chain/advisories/evidence?cve_id=CVE-2024-0001",
		"/api/v0/supply-chain/vulnerabilities/GHSA-1234-5678-abcd",
		"/api/v1/supply-chain/vulnerabilities/CVE-2024-0001",
		"/api/v0/supply-chain/vulnerabilities/GHSA-1234-5678-abcd/",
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
	counter.AssertZero(t, "supply-chain advisory ON success")
	if library.callCount() != int64(len(targets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), len(targets))
	}
	snap := tel.snapshot()
	if snap.authorizer["supply_chain"][decisionAllow] != uint64(len(targets)) {
		t.Errorf("authorizer allows = %v, want %d for supply_chain", snap.authorizer["supply_chain"], len(targets))
	}
	if snap.dispatches["supply_chain"][viaNative][outcomeLocalOK] != uint64(len(targets)) {
		t.Errorf("dispatches = %v, want %d native local_ok rows", snap.dispatches["supply_chain"], len(targets))
	}
}

// TestSupplyChainAdvisoryOnNoStoreAnswersLocal503 pins the critical
// mixed lane: flag ON with a library attached but no reader pool
// behind it (store not ready) answers the dest local 503 on every
// advisory route — never the library's own store-down shape, never a
// relay, zero core contact, zero library contact on those routes —
// while the static scanner route keeps serving locally.
func TestSupplyChainAdvisoryOnNoStoreAnswersLocal503(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := advisoryServer(t, library, false, nil)

	for _, target := range advisoryTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveScanner(handler, target, accept)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s Accept %q: status = %d Retry-After %q, want the permanent local 503", target, accept, rec.Code, rec.Header().Get("Retry-After"))
			}
			if !strings.Contains(rec.Body.String(), "supply-chain compute is not configured") {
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
	counter.AssertZero(t, "supply-chain advisory ON no store")

	// The static route is unaffected by the missing store.
	rec := serveScanner(handler, scannerContractTarget, "")
	if rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != 0 {
		t.Errorf("scanner with no store = %d %q (core hits %d), want the local 200", rec.Code, rec.Body.String(), core.hits)
	}
	if library.callCount() != 1 {
		t.Errorf("library calls = %d, want 1 (the scanner call)", library.callCount())
	}
}

// TestSupplyChainAdvisoryOnUnconfiguredLibrary503 pins the ON lane
// with no library mux attached at all: the permanent local 503 on
// every advisory route, never a relay.
func TestSupplyChainAdvisoryOnUnconfiguredLibrary503(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := advisoryServer(t, nil, true, nil)
	for _, target := range advisoryTargets {
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s: status = %d Retry-After %q, want the permanent 503", target, rec.Code, rec.Header().Get("Retry-After"))
		}
		if !strings.Contains(rec.Body.String(), "supply-chain compute is not configured") {
			t.Errorf("%s: body = %q, want the unconfigured message", target, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
	}
	counter.AssertZero(t, "supply-chain advisory ON unconfigured")
}

// TestSupplyChainAdvisoryOnGateMatrix pins the untouched D6 gate on
// the ON store-ready lane: foreign credential classes relay
// explicitly to core, credential-less and junk-cookie callers get
// the dest 401, and neither reaches the library.
func TestSupplyChainAdvisoryOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := advisoryServer(t, library, true, nil)
	for _, target := range advisoryTargets {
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
		t.Errorf("library calls = %d, want 0 (no shared-key call)", library.callCount())
	}
}

// TestSupplyChainAdvisoryOnDenyBranchShapePinned pins the unreachable
// deny branch on the advisory local lane: the D6 family 403 in both
// shapes with zero library contact.
func TestSupplyChainAdvisoryOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).
		WithSupplyChainCompute(true).WithSupplyChainStoreReady(true).WithSupplyChainLibrary(library)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, "/api/v0/supply-chain/advisories")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveSupplyChainAdvisoryLocalAs(rec, req, false)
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

// TestSupplyChainAdvisoryOnUnconfiguredOriginFailsClosed pins the
// local 503 when no core origin is configured, with zero library
// contact — the standing fail-closed rule every sibling lane keeps.
func TestSupplyChainAdvisoryOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("", skeletonTestKey).WithSupplyChainCompute(true).
		WithSupplyChainStoreReady(true).WithSupplyChainLibrary(library)
	for _, target := range advisoryTargets {
		rec := serveScanner(srv.Handler(DefaultV0Sunset), target, "")
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s: status = %d Retry-After %q, want the permanent 503", target, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestSupplyChainAdvisoryOnRealLibraryNoStoreNever500s proves the
// store gate against the real pinned library: a DB-nil library mux
// answers these routes with its own store-down 500 (settled
// empirically against coreserve v0.4.1), so with the store not ready
// the seam must answer its local 503 without ever handing the
// library the request — the 500 must not leak.
func TestSupplyChainAdvisoryOnRealLibraryNoStoreNever500s(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t) // DB nil, as in the pilot boot
	_, handler, core, counter := advisoryServer(t, library, false, nil)
	for _, target := range []string{
		"/api/v0/supply-chain/advisories?limit=10",
		"/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001",
		"/api/v0/supply-chain/vulnerabilities/CVE-2024-0001",
	} {
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d %q, want the dest local 503, never the library store-down answer", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "read failed") {
			t.Errorf("%s: body %q is the library's store-down shape", target, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain advisory real library no store")
}

// TestSupplyChainAdvisoryOnBudgetExpiryAnswersRetryable503 pins the
// expired-budget/no-write leg on one advisory route, the scanner
// leg's sibling (both ride the shared local serve): a library that
// blocks past the tiny test budget gets the lane's retryable local
// 503 filed as local_retryable_503, never an implicit empty 200.
func TestSupplyChainAdvisoryOnBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv, _, core, counter := advisoryServer(t, silentSupplyChainLibrary{}, true, tel)
	srv.supplyChainBudget = supplyChainTestBudget

	rec := serveScanner(srv.Handler(DefaultV0Sunset), "/api/v0/supply-chain/advisories?limit=10", "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != supplyChainBudgetRetryAfter {
		t.Fatalf("status = %d Retry-After %q, want the retryable lane 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0 (never relay)", core.hits)
	}
	counter.AssertZero(t, "supply-chain advisory budget expiry")
	snap := tel.snapshot()
	if snap.dispatches["supply_chain"][viaNative][outcomeLocalRetryable] != 1 {
		t.Errorf("dispatches = %v, want 1 native local_retryable_503 row", snap.dispatches["supply_chain"])
	}
}

// TestZeroCore_SupplyChainAdvisoryClaim is the static half of the
// L-ADV zero-core claim (eshu-hq/eshu-api#295, #296, #310): the
// flag-ON advisory closure reaches no core sink for the shared-key
// class on any of the three routes. Foreign credential classes keep
// their documented relay through the D6 gate and are not claimed.
func TestZeroCore_SupplyChainAdvisoryClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/supply-chain/advisories", Handler: "Server.serveSupplyChainAdvisoryLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/supply-chain/advisories/evidence", Handler: "Server.serveSupplyChainAdvisoryLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/supply-chain/vulnerabilities/{advisory_id}", Handler: "Server.serveSupplyChainAdvisoryLocal", Credential: "shared-key"},
	})
}
