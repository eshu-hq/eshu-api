// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-CIMG lane matrix (eshu-hq/eshu-api#297, #298,
// #299, epic #69): the flag matrix per container-image identity
// route, the store-ready gate shared with L-ADV, the untouched D6
// gate matrix, and the zero-core census claims. Differential byte
// parity lives in api/supplychain_container_parity_test.go; live
// reader-role parity in
// cmd/eshu-api/supplychain_container_images_live_test.go.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// containerTargets are the L-CIMG route spellings the matrix drives.
var containerTargets = []string{
	"/api/v0/supply-chain/container-images/identities",
	"/api/v0/supply-chain/container-images/identities/count",
	"/api/v0/supply-chain/container-images/identities/inventory",
}

// TestSupplyChainContainerOffRollbackRelaysByteForByte pins the OFF
// lane per route and the OFF rollback after ON.
func TestSupplyChainContainerOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := advisoryServer(t, library, true, nil)
	srv.WithSupplyChainCompute(false)
	for _, target := range containerTargets {
		before := core.hits
		rec := serveScanner(handler, target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("OFF %s = %d %q (core hits +%d), want the relayed core 200", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	if library.callCount() != 0 || counter.Calls() != len(containerTargets) {
		t.Fatalf("OFF: library calls %d, counter %d; want 0 and %d", library.callCount(), counter.Calls(), len(containerTargets))
	}
	srv.WithSupplyChainCompute(true)
	for _, target := range containerTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body || core.hits != before {
			t.Errorf("ON %s = %d %q with core hits +%d, want a local 200 and no core hit", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
	srv.WithSupplyChainCompute(false)
	for _, target := range containerTargets {
		before := core.hits
		if rec := serveScanner(handler, target, ""); rec.Code != http.StatusOK || rec.Body.String() != core.body || core.hits != before+1 {
			t.Errorf("rollback %s = %d %q (core hits +%d), want the OFF answer again", target, rec.Code, rec.Body.String(), core.hits-before)
		}
	}
}

// TestSupplyChainContainerOnRoutingAndZeroCore pins ON store-ready
// routing on every spelling the wave gate carries.
func TestSupplyChainContainerOnRoutingAndZeroCore(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := advisoryServer(t, library, true, tel)
	targets := []string{
		"/api/v0/supply-chain/container-images/identities",
		"/api/v1/supply-chain/container-images/identities",
		"/api/v0/supply-chain/container-images/identities/",
		"/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:a",
		"/api/v0/supply-chain/container-images/identities/count",
		"/api/v1/supply-chain/container-images/identities/count",
		"/api/v0/supply-chain/container-images/identities/count/",
		"/api/v0/supply-chain/container-images/identities/count?outcome=exact_digest",
		"/api/v0/supply-chain/container-images/identities/inventory",
		"/api/v1/supply-chain/container-images/identities/inventory",
		"/api/v0/supply-chain/container-images/identities/inventory/",
		"/api/v0/supply-chain/container-images/identities/inventory?group_by=repository_id&limit=5&offset=5",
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
	counter.AssertZero(t, "supply-chain container ON success")
	if library.callCount() != int64(len(targets)) {
		t.Errorf("library calls = %d, want %d", library.callCount(), len(targets))
	}
	snap := tel.snapshot()
	if snap.dispatches["supply_chain"][viaNative][outcomeLocalOK] != uint64(len(targets)) {
		t.Errorf("dispatches = %v, want %d native local_ok rows", snap.dispatches["supply_chain"], len(targets))
	}
}

// TestSupplyChainContainerOnNoStoreAnswersLocal503 pins the mixed
// lane: ON with no reader pool answers the local 503 on the
// container routes before the library, while the static scanner
// route and (unchanged) advisory store-gating keep their shapes.
func TestSupplyChainContainerOnNoStoreAnswersLocal503(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := advisoryServer(t, library, false, nil)
	for _, target := range containerTargets {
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
	// Advisory routes are unaffected by this leaf: same 503.
	if rec := serveScanner(handler, "/api/v0/supply-chain/advisories?limit=10", ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("advisory with no store = %d, want the unchanged local 503", rec.Code)
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "supply-chain container ON no store")
	if rec := serveScanner(handler, scannerContractTarget, ""); rec.Code != http.StatusOK || rec.Body.String() != library.body {
		t.Errorf("scanner with no store = %d %q, want the local 200", rec.Code, rec.Body.String())
	}
}

// TestSupplyChainContainerOnGateMatrix pins the untouched D6 gate.
func TestSupplyChainContainerOnGateMatrix(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := advisoryServer(t, library, true, nil)
	for _, target := range containerTargets {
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
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		before := core.hits
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("%s credential-less: %d with core hits +%d, want the dest 401", target, rec.Code, core.hits-before)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestSupplyChainContainerOnRealLibraryNoStoreNever500s proves the
// store gate against the real pinned library with DB nil.
func TestSupplyChainContainerOnRealLibraryNoStoreNever500s(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	_, handler, core, counter := advisoryServer(t, library, false, nil)
	for _, target := range []string{
		"/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:a",
		"/api/v0/supply-chain/container-images/identities/count",
		"/api/v0/supply-chain/container-images/identities/inventory",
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
	counter.AssertZero(t, "supply-chain container real library no store")
}

// TestZeroCore_SupplyChainContainerClaim is the static half of the
// L-CIMG zero-core claim (#297, #298, #299).
func TestZeroCore_SupplyChainContainerClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/supply-chain/container-images/identities", Handler: "Server.serveSupplyChainContainerLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/supply-chain/container-images/identities/count", Handler: "Server.serveSupplyChainContainerLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/supply-chain/container-images/identities/inventory", Handler: "Server.serveSupplyChainContainerLocal", Credential: "shared-key"},
	})
}
