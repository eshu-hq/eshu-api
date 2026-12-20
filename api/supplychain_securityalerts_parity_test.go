// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-SECALERT differential parity (eshu-hq/eshu-api#307,
// #308, #309): dest flag-ON store-ready vs the pinned library mux
// standalone, and vs the flag-OFF forward from a core origin that
// IS that mux. Both muxes are DB nil here, so store legs answer the
// library's store-down shape identically; data parity over the
// least-privilege reader role is the live proof in
// cmd/eshu-api/supplychain_securityalerts_live_test.go.

import (
	"net/http"
	"testing"
)

const securityAlertsBase = "/api/v0/supply-chain/security-alerts/reconciliations"

var securityAlertsParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"list cve", securityAlertsBase + "?limit=10&cve_id=CVE-2026-0001", ""},
	{"list envelope", securityAlertsBase + "?limit=10&cve_id=CVE-2026-0001", EnvelopeMIME},
	{"list ghsa", securityAlertsBase + "?limit=10&ghsa_id=GHSA-aaaa-bbbb-cccc", ""},
	{"list provider", securityAlertsBase + "?limit=10&provider=github", ""},
	{"list package", securityAlertsBase + "?limit=10&package_id=npm:lodash", ""},
	{"list repository", securityAlertsBase + "?limit=10&repository_id=repo:acme/widgets", ""},
	{"list provider state", securityAlertsBase + "?limit=10&cve_id=CVE-2026-0001&provider_state=open", ""},
	{"list reconciliation status", securityAlertsBase + "?limit=10&cve_id=CVE-2026-0001&reconciliation_status=matched", ""},
	{"list combined", securityAlertsBase + "?limit=10&provider=github&package_id=npm:lodash&provider_state=fixed&reconciliation_status=fixed", ""},
	{"list cursor", securityAlertsBase + "?limit=10&cve_id=CVE-2026-0001&after_reconciliation_id=rec-1", ""},
	{"list missing limit", securityAlertsBase + "?cve_id=CVE-2026-0001", ""},
	{"list limit zero", securityAlertsBase + "?limit=0&cve_id=CVE-2026-0001", ""},
	{"list limit negative", securityAlertsBase + "?limit=-1&cve_id=CVE-2026-0001", ""},
	{"list limit at bound", securityAlertsBase + "?limit=200&cve_id=CVE-2026-0001", ""},
	{"list limit over bound", securityAlertsBase + "?limit=201&cve_id=CVE-2026-0001", ""},
	{"list limit bad", securityAlertsBase + "?limit=abc&cve_id=CVE-2026-0001", ""},
	{"list no scope", securityAlertsBase + "?limit=10", ""},
	{"list filters only no scope", securityAlertsBase + "?limit=10&provider_state=open&reconciliation_status=matched", ""},
	{"list trailing slash", securityAlertsBase + "/?limit=10&cve_id=CVE-2026-0001", ""},
	{"list v1 alias", "/api/v1/supply-chain/security-alerts/reconciliations?limit=10&cve_id=CVE-2026-0001", ""},
	{"count plain", securityAlertsBase + "/count", ""},
	{"count envelope", securityAlertsBase + "/count", EnvelopeMIME},
	{"count cve", securityAlertsBase + "/count?cve_id=CVE-2026-0001", ""},
	{"count repository", securityAlertsBase + "/count?repository_id=repo:acme/widgets", ""},
	{"count provider state", securityAlertsBase + "/count?provider_state=dismissed", ""},
	{"count reconciliation status", securityAlertsBase + "/count?reconciliation_status=stale", ""},
	{"count combined", securityAlertsBase + "/count?provider=github&provider_state=open&reconciliation_status=matched", ""},
	{"count trailing slash", securityAlertsBase + "/count/", ""},
	{"count v1 alias", "/api/v1/supply-chain/security-alerts/reconciliations/count", ""},
	{"inventory default", securityAlertsBase + "/inventory", ""},
	{"inventory envelope", securityAlertsBase + "/inventory", EnvelopeMIME},
	{"inventory by status", securityAlertsBase + "/inventory?group_by=reconciliation_status", ""},
	{"inventory by provider", securityAlertsBase + "/inventory?group_by=provider", ""},
	{"inventory by provider state", securityAlertsBase + "/inventory?group_by=provider_state", ""},
	{"inventory by repository", securityAlertsBase + "/inventory?group_by=repository_id", ""},
	{"inventory by package", securityAlertsBase + "/inventory?group_by=package_id", ""},
	{"inventory bad group", securityAlertsBase + "/inventory?group_by=ecosystem", ""},
	{"inventory bad group case", securityAlertsBase + "/inventory?group_by=Provider", ""},
	{"inventory scoped", securityAlertsBase + "/inventory?group_by=provider&repository_id=repo:acme/widgets", ""},
	{"inventory filtered", securityAlertsBase + "/inventory?group_by=package_id&provider_state=open&reconciliation_status=unmatched", ""},
	{"inventory limit at bound", securityAlertsBase + "/inventory?limit=500", ""},
	{"inventory limit over bound", securityAlertsBase + "/inventory?limit=501", ""},
	{"inventory limit zero", securityAlertsBase + "/inventory?limit=0", ""},
	{"inventory limit bad", securityAlertsBase + "/inventory?limit=abc", ""},
	{"inventory offset at bound", securityAlertsBase + "/inventory?offset=10000", ""},
	{"inventory offset over bound", securityAlertsBase + "/inventory?offset=10001", ""},
	{"inventory offset negative", securityAlertsBase + "/inventory?offset=-1", ""},
	{"inventory offset bad", securityAlertsBase + "/inventory?offset=x", ""},
	{"inventory paged", securityAlertsBase + "/inventory?group_by=provider&limit=5&offset=5", ""},
	{"inventory trailing slash", securityAlertsBase + "/inventory/", ""},
	{"inventory v1 alias", "/api/v1/supply-chain/security-alerts/reconciliations/inventory?group_by=provider", ""},
}

// TestSupplyChainSecurityAlertsParityVsLibraryStandalone is the
// hermetic differential proof against the standalone library mux.
func TestSupplyChainSecurityAlertsParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv, handler, core := advisoryServer(t, library, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range securityAlertsParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestSupplyChainSecurityAlertsParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestSupplyChainSecurityAlertsParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv := NewServer(skeletonTestKey).WithSupplyChainLibrary(library).WithSupplyChainStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range securityAlertsParityInputs {
		srv.WithSupplyChainCompute(false)
		off := serveScannerIdentical(handler, in.target, in.accept)
		if off.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s off: status = %d %q, want 503", in.name, off.Code, off.Body.String())
		}
		assertBackendUnavailable(t, off)
		want := serveScannerIdentical(standalone, in.target, in.accept)
		srv.WithSupplyChainCompute(true)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
}

// TestSupplyChainSecurityAlertsOnUsesNoDefaultClient pins zero
// default-client calls. Not parallel: swaps DefaultTransport.
func TestSupplyChainSecurityAlertsOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := advisoryServer(t, library, true, nil)
	for _, in := range securityAlertsParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
