// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-IMPACT lane matrix (eshu-hq/eshu-api#300, #301,
// #302, #303, epic #69): the flag matrix per impact route, the
// store-ready gate shared with L-ADV and L-CIMG, the untouched D6
// gate matrix, and the zero-core census claims. Differential byte
// parity lives in api/supplychain_impact_parity_test.go; live
// reader-role parity in
// cmd/eshu-api/supplychain_impact_live_test.go.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// impactTargets are the L-IMPACT route spellings the matrix drives.
var impactTargets = []string{
	"/api/v0/supply-chain/impact/explain",
	"/api/v0/supply-chain/impact/findings",
	"/api/v0/supply-chain/impact/findings/count",
	"/api/v0/supply-chain/impact/inventory",
}

// TestSupplyChainImpactOffRollbackRelaysByteForByte pins the OFF
// lane per route and the OFF rollback after ON.
func TestSupplyChainImpactOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := advisoryServer(t, library, true, nil)
	srv.WithSupplyChainCompute(false)
	for _, target := range impactTargets {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("OFF %s = %d %q (core hits +%d), want the relayed core 200", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	if library.callCount() != 0 || counter.Calls() != len(impactTargets) {
		t.Fatalf("OFF: library calls %d, counter %d; want 0 and %d", library.callCount(), counter.Calls(), len(impactTargets))
	}
	srv.WithSupplyChainCompute(true)
	for _, target := range impactTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 200 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithSupplyChainCompute(false)
	for _, target := range impactTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("rollback %s = %d %q (core hits +%d), want the OFF answer again", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestSupplyChainImpactOnRoutingAndZeroCore pins ON store-ready
// routing on every spelling the wave gate carries.
func TestSupplyChainImpactOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := advisoryServer(t, library, true, tel)
	targets := []string{
		"/api/v0/supply-chain/impact/explain",
		"/api/v1/supply-chain/impact/explain",
		"/api/v0/supply-chain/impact/explain/",
		"/api/v0/supply-chain/impact/explain?finding_id=f1",
		"/api/v0/supply-chain/impact/findings",
		"/api/v1/supply-chain/impact/findings",
		"/api/v0/supply-chain/impact/findings/",
		"/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001",
		"/api/v0/supply-chain/impact/findings/count",
		"/api/v1/supply-chain/impact/findings/count",
		"/api/v0/supply-chain/impact/findings/count/",
		"/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets",
		"/api/v0/supply-chain/impact/inventory",
		"/api/v1/supply-chain/impact/inventory",
		"/api/v0/supply-chain/impact/inventory/",
		"/api/v0/supply-chain/impact/inventory?group_by=service_id&limit=5&offset=5",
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
	counter.AssertZero(t, "supply-chain impact ON success")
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

// TestSupplyChainImpactOnNoStoreAnswersLocal503 pins the mixed
// lane: ON with no reader pool answers the local 503 on the impact
// routes before the library, while the static scanner route and
// the sibling store-backed routes keep their shapes.
func TestSupplyChainImpactOnNoStoreAnswersLocal503(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := advisoryServer(t, library, false, nil)
	for _, target := range impactTargets {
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
	// Sibling store-backed routes keep the same 503; this leaf
	// widens the store-backed set only.
	for _, target := range []string{
		"/api/v0/supply-chain/advisories?limit=10",
		"/api/v0/supply-chain/container-images/identities/count",
	} {
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s with no store = %d, want the unchanged local 503", target, rec.Code)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain impact ON no store")
	if rec := serveScanner(handler, scannerContractTarget, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body {
		t.Errorf("scanner with no store = %d %q, want the local 200", rec.Code, rec.Body.String())
	}
	if library.callCount() != 1 {
		t.Errorf("library calls = %d, want 1 (the scanner call)", library.callCount())
	}
}

// TestSupplyChainImpactOnUnconfiguredLibrary503 pins the ON lane
// with no library mux attached: the permanent local 503 on every
// impact route, never a relay.
func TestSupplyChainImpactOnUnconfiguredLibrary503(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := advisoryServer(t, nil, true, nil)
	for _, target := range impactTargets {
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
	counter.AssertZero(t, "supply-chain impact ON unconfigured")
}

// TestSupplyChainImpactOnGateMatrix pins the untouched D6 gate on
// the ON store-ready lane.
func TestSupplyChainImpactOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := advisoryServer(t, library, true, nil)
	for _, target := range impactTargets {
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

// TestSupplyChainImpactOnDenyBranchShapePinned pins the unreachable
// deny branch on the impact local lane.
func TestSupplyChainImpactOnDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).
		WithSupplyChainCompute(true).WithSupplyChainStoreReady(true).WithSupplyChainLibrary(library)
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		req := authedRequest(http.MethodGet, "/api/v0/supply-chain/impact/findings")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		srv.serveSupplyChainImpactLocalAs(rec, req, false)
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

// TestSupplyChainImpactOnUnconfiguredOriginFailsClosed pins the
// local 503 when no core origin is configured.
func TestSupplyChainImpactOnUnconfiguredOriginFailsClosed(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("", skeletonTestKey).WithSupplyChainCompute(true).
		WithSupplyChainStoreReady(true).WithSupplyChainLibrary(library)
	for _, target := range impactTargets {
		rec := serveScanner(srv.Handler(DefaultV0Sunset), target, "")
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s: status = %d Retry-After %q, want the permanent 503", target, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestSupplyChainImpactOnRealLibraryNoStoreNever500s proves the
// store gate against the real pinned library with DB nil.
func TestSupplyChainImpactOnRealLibraryNoStoreNever500s(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	_, handler, core, counter := advisoryServer(t, library, false, nil)
	for _, target := range []string{
		"/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001",
		"/api/v0/supply-chain/impact/findings/count?cve_id=CVE-2024-0001",
		"/api/v0/supply-chain/impact/inventory?cve_id=CVE-2024-0001",
		"/api/v0/supply-chain/impact/explain?finding_id=f1",
	} {
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d %q, want the dest local 503", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "read failed") {
			t.Errorf("%s: body %q is the library's store-down shape", target, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain impact real library no store")
}

// TestZeroCore_SupplyChainImpactClaim is the static half of the
// L-IMPACT zero-core claim (#300, #301, #302, #303).
func TestZeroCore_SupplyChainImpactClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/supply-chain/impact/explain", Handler: "Server.serveSupplyChainImpactLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/supply-chain/impact/findings", Handler: "Server.serveSupplyChainImpactLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/supply-chain/impact/findings/count", Handler: "Server.serveSupplyChainImpactLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/supply-chain/impact/inventory", Handler: "Server.serveSupplyChainImpactLocal", Credential: "shared-key"},
	})
}
