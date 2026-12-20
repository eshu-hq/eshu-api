// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Supply-chain L-SBOM differential parity (eshu-hq/eshu-api#304,
// #305, #306): dest flag-ON store-ready vs the pinned library mux
// standalone, and vs the flag-OFF forward from a core origin that
// IS that mux. Both muxes are DB nil here, so store legs answer the
// library's store-down shape identically; data parity over the
// least-privilege reader role is the live proof in
// cmd/eshu-api/supplychain_sbom_live_test.go.

import (
	"net/http"
	"testing"
)

const sbomBase = "/api/v0/supply-chain/sbom-attestations/attachments"

var sbomParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"list subject digest", sbomBase + "?limit=10&subject_digest=sha256:a", ""},
	{"list envelope", sbomBase + "?limit=10&subject_digest=sha256:a", EnvelopeMIME},
	{"list digest alias", sbomBase + "?limit=10&digest=sha256:a", ""},
	{"list document id", sbomBase + "?limit=10&document_id=doc-1", ""},
	{"list document digest", sbomBase + "?limit=10&document_digest=sha256:b", ""},
	{"list repository", sbomBase + "?limit=10&repository_id=repo:acme/widgets", ""},
	{"list workload", sbomBase + "?limit=10&workload_id=deploy/web", ""},
	{"list service", sbomBase + "?limit=10&service_id=svc:web", ""},
	{"list status", sbomBase + "?limit=10&subject_digest=sha256:a&attachment_status=attached_verified", ""},
	{"list kind", sbomBase + "?limit=10&subject_digest=sha256:a&artifact_kind=sbom", ""},
	{"list combined", sbomBase + "?limit=10&repository_id=repo:acme/widgets&attachment_status=attached_verified&artifact_kind=attestation", ""},
	{"list cursor", sbomBase + "?limit=10&subject_digest=sha256:a&after_attachment_id=att-1", ""},
	{"list missing limit", sbomBase + "?subject_digest=sha256:a", ""},
	{"list limit zero", sbomBase + "?limit=0&subject_digest=sha256:a", ""},
	{"list limit negative", sbomBase + "?limit=-1&subject_digest=sha256:a", ""},
	{"list limit at bound", sbomBase + "?limit=200&subject_digest=sha256:a", ""},
	{"list limit over bound", sbomBase + "?limit=201&subject_digest=sha256:a", ""},
	{"list limit bad", sbomBase + "?limit=abc&subject_digest=sha256:a", ""},
	{"list no scope", sbomBase + "?limit=10", ""},
	{"list trailing slash", sbomBase + "/?limit=10&subject_digest=sha256:a", ""},
	{"list v1 alias", "/api/v1/supply-chain/sbom-attestations/attachments?limit=10&subject_digest=sha256:a", ""},
	{"count plain", sbomBase + "/count", ""},
	{"count envelope", sbomBase + "/count", EnvelopeMIME},
	{"count subject", sbomBase + "/count?subject_digest=sha256:a", ""},
	{"count document", sbomBase + "/count?document_id=doc-1", ""},
	{"count repository", sbomBase + "/count?repository_id=repo:acme/widgets", ""},
	{"count workload", sbomBase + "/count?workload_id=deploy/web", ""},
	{"count status", sbomBase + "/count?attachment_status=attached_verified", ""},
	{"count bad status", sbomBase + "/count?attachment_status=nope", ""},
	{"count kind", sbomBase + "/count?artifact_kind=sbom", ""},
	{"count bad kind", sbomBase + "/count?artifact_kind=nope", ""},
	{"count trailing slash", sbomBase + "/count/", ""},
	{"count v1 alias", "/api/v1/supply-chain/sbom-attestations/attachments/count", ""},
	{"inventory default", sbomBase + "/inventory", ""},
	{"inventory envelope", sbomBase + "/inventory", EnvelopeMIME},
	{"inventory by status", sbomBase + "/inventory?group_by=attachment_status", ""},
	{"inventory by kind", sbomBase + "/inventory?group_by=artifact_kind", ""},
	{"inventory by digest", sbomBase + "/inventory?group_by=subject_digest", ""},
	{"inventory bad group", sbomBase + "/inventory?group_by=document_id", ""},
	{"inventory bad group case", sbomBase + "/inventory?group_by=Attachment_Status", ""},
	{"inventory scoped", sbomBase + "/inventory?group_by=artifact_kind&repository_id=repo:acme/widgets", ""},
	{"inventory bad status", sbomBase + "/inventory?attachment_status=nope", ""},
	{"inventory bad kind", sbomBase + "/inventory?artifact_kind=nope", ""},
	{"inventory limit at bound", sbomBase + "/inventory?limit=500", ""},
	{"inventory limit over bound", sbomBase + "/inventory?limit=501", ""},
	{"inventory limit zero", sbomBase + "/inventory?limit=0", ""},
	{"inventory limit bad", sbomBase + "/inventory?limit=abc", ""},
	{"inventory offset at bound", sbomBase + "/inventory?offset=10000", ""},
	{"inventory offset over bound", sbomBase + "/inventory?offset=10001", ""},
	{"inventory offset negative", sbomBase + "/inventory?offset=-1", ""},
	{"inventory offset bad", sbomBase + "/inventory?offset=x", ""},
	{"inventory paged", sbomBase + "/inventory?group_by=subject_digest&limit=5&offset=5", ""},
	{"inventory trailing slash", sbomBase + "/inventory/", ""},
	{"inventory v1 alias", "/api/v1/supply-chain/sbom-attestations/attachments/inventory?group_by=artifact_kind", ""},
}

// TestSupplyChainSBOMParityVsLibraryStandalone is the hermetic
// differential proof against the standalone library mux.
func TestSupplyChainSBOMParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv, handler, core := advisoryServer(t, library, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range sbomParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestSupplyChainSBOMParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestSupplyChainSBOMParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv := NewServer(skeletonTestKey).WithSupplyChainLibrary(library).WithSupplyChainStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range sbomParityInputs {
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

// TestSupplyChainSBOMOnUsesNoDefaultClient pins zero
// default-client calls. Not parallel: swaps DefaultTransport.
func TestSupplyChainSBOMOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := advisoryServer(t, library, true, nil)
	for _, in := range sbomParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
