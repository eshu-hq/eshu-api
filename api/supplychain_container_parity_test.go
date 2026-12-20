// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-CIMG differential parity (eshu-hq/eshu-api#297,
// #298, #299): dest flag-ON store-ready vs the pinned library mux
// standalone, and vs the flag-OFF forward from a core origin that
// IS that mux. Both muxes are DB nil here, so store legs answer the
// library's store-down shape identically on both sides; data parity
// over the least-privilege reader role is the live proof in
// cmd/eshu-api/supplychain_container_images_live_test.go.

import (
	"net/http"
	"testing"
)

var containerParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"list digest", "/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:a", ""},
	{"list envelope", "/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:a", EnvelopeMIME},
	{"list missing limit", "/api/v0/supply-chain/container-images/identities?digest=sha256:a", ""},
	{"list bad limit", "/api/v0/supply-chain/container-images/identities?limit=abc&digest=sha256:a", ""},
	{"list limit over bound", "/api/v0/supply-chain/container-images/identities?limit=100000&digest=sha256:a", ""},
	{"list no scope", "/api/v0/supply-chain/container-images/identities?limit=10", ""},
	{"list bad outcome", "/api/v0/supply-chain/container-images/identities?limit=10&outcome=exact-digest", ""},
	{"list outcome", "/api/v0/supply-chain/container-images/identities?limit=10&outcome=exact_digest", ""},
	{"list image ref", "/api/v0/supply-chain/container-images/identities?limit=10&image_ref=ghcr.io/acme/app:1", ""},
	{"list repository", "/api/v0/supply-chain/container-images/identities?limit=10&repository_id=ghcr.io/acme/app", ""},
	{"list source repository", "/api/v0/supply-chain/container-images/identities?limit=10&source_repository_id=repo:acme/app", ""},
	{"list cursor", "/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:a&after_identity_id=reducer_container_image_identity:abc", ""},
	{"list trailing slash", "/api/v0/supply-chain/container-images/identities/?limit=10&digest=sha256:a", ""},
	{"list v1 alias", "/api/v1/supply-chain/container-images/identities?limit=10&digest=sha256:a", ""},
	{"count plain", "/api/v0/supply-chain/container-images/identities/count", ""},
	{"count envelope", "/api/v0/supply-chain/container-images/identities/count", EnvelopeMIME},
	{"count filtered", "/api/v0/supply-chain/container-images/identities/count?digest=sha256:a&outcome=tag_resolved", ""},
	{"count bad outcome", "/api/v0/supply-chain/container-images/identities/count?outcome=nope", ""},
	{"count source repository", "/api/v0/supply-chain/container-images/identities/count?source_repository_id=repo:acme/app", ""},
	{"count trailing slash", "/api/v0/supply-chain/container-images/identities/count/", ""},
	{"count v1 alias", "/api/v1/supply-chain/container-images/identities/count", ""},
	{"inventory default", "/api/v0/supply-chain/container-images/identities/inventory", ""},
	{"inventory envelope", "/api/v0/supply-chain/container-images/identities/inventory", EnvelopeMIME},
	{"inventory by outcome", "/api/v0/supply-chain/container-images/identities/inventory?group_by=outcome", ""},
	{"inventory by strength", "/api/v0/supply-chain/container-images/identities/inventory?group_by=identity_strength", ""},
	{"inventory by repository", "/api/v0/supply-chain/container-images/identities/inventory?group_by=repository_id", ""},
	{"inventory bad group", "/api/v0/supply-chain/container-images/identities/inventory?group_by=digest", ""},
	{"inventory bad limit", "/api/v0/supply-chain/container-images/identities/inventory?limit=abc", ""},
	{"inventory limit over bound", "/api/v0/supply-chain/container-images/identities/inventory?limit=100000", ""},
	{"inventory bad offset", "/api/v0/supply-chain/container-images/identities/inventory?offset=-1", ""},
	{"inventory offset over bound", "/api/v0/supply-chain/container-images/identities/inventory?offset=10001", ""},
	{"inventory paged", "/api/v0/supply-chain/container-images/identities/inventory?group_by=repository_id&limit=5&offset=5", ""},
	{"inventory filtered", "/api/v0/supply-chain/container-images/identities/inventory?outcome=exact_digest&repository_id=ghcr.io/acme/app", ""},
	{"inventory trailing slash", "/api/v0/supply-chain/container-images/identities/inventory/", ""},
	{"inventory v1 alias", "/api/v1/supply-chain/container-images/identities/inventory?group_by=outcome", ""},
}

// TestSupplyChainContainerParityVsLibraryStandalone is the hermetic
// differential proof against the standalone library mux.
func TestSupplyChainContainerParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv, handler, core := advisoryServer(t, library, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range containerParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestSupplyChainContainerParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestSupplyChainContainerParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv := NewServer(skeletonTestKey).WithSupplyChainLibrary(library).WithSupplyChainStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range containerParityInputs {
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

// TestSupplyChainContainerOnUsesNoDefaultClient pins zero
// default-client calls on the real-library serve. Not parallel: it
// swaps http.DefaultTransport.
func TestSupplyChainContainerOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := advisoryServer(t, library, true, nil)
	for _, in := range containerParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
