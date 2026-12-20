// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #293 differential parity (eshu-hq/eshu-api#293): dest
// flag-ON store-ready vs the pinned library mux standalone, and
// vs the flag-OFF forward from a core origin that IS that mux.
// Both muxes are DB nil here, so the store legs answer the
// library's pipeline 500 identically on both sides — this suite
// proves the seam adds no byte; data parity over the
// least-privilege reader role (including the Terraform-state
// evidence this selection adds) is the live proof in
// cmd/eshu-api/status_pipeline_live_test.go.

import (
	"net/http"
	"testing"
)

var pipelineParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"plain", "/api/v0/status/pipeline", ""},
	{"envelope", "/api/v0/status/pipeline", EnvelopeMIME},
	{"trailing slash", "/api/v0/status/pipeline/", ""},
	{"v1 alias", "/api/v1/status/pipeline", ""},
	{"v1 envelope", "/api/v1/status/pipeline", EnvelopeMIME},
	{"scope query", "/api/v0/status/pipeline?scope_id=st-scope", ""},
	{"with query", "/api/v0/status/pipeline?ignored=1", ""},
}

// TestStatusPipelineParityVsLibraryStandalone is the hermetic
// differential proof against the standalone library mux.
func TestStatusPipelineParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv, handler, core := statusServer(t, library, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range pipelineParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestStatusPipelineParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestStatusPipelineParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv := NewServer(skeletonTestKey).WithStatusLibrary(library).WithStatusStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range pipelineParityInputs {
		srv.WithStatusCompute(false)
		off := serveScannerIdentical(handler, in.target, in.accept)
		if off.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s off: status = %d %q, want 503", in.name, off.Code, off.Body.String())
		}
		assertBackendUnavailable(t, off)
		want := serveScannerIdentical(standalone, in.target, in.accept)
		srv.WithStatusCompute(true)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
}

// TestStatusPipelineOnUsesNoDefaultClient pins zero
// default-client calls on the real-library serve. Not parallel:
// swaps DefaultTransport.
func TestStatusPipelineOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := statusServer(t, library, true, nil)
	for _, in := range pipelineParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
