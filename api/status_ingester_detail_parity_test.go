// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #290 differential parity (eshu-hq/eshu-api#290): dest
// flag-ON store-ready vs the pinned library mux standalone, and
// vs the flag-OFF forward from a core origin that IS that mux.
// Both muxes are DB nil here, so the known-ingester store legs
// answer the library's ingester 500 identically on both sides
// while the unknown-ingester legs answer the real handler 404
// ahead of any store read — this suite proves the seam adds no
// byte; data parity over the least-privilege reader role is the
// live proof in cmd/eshu-api/status_ingester_detail_live_test.go.

import (
	"net/http"
	"testing"
)

var ingesterDetailParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"status known", "/api/v0/status/ingesters/repository", ""},
	{"status known envelope", "/api/v0/status/ingesters/repository", EnvelopeMIME},
	{"status unknown", "/api/v0/status/ingesters/nope", ""},
	{"status unknown envelope", "/api/v0/status/ingesters/nope", EnvelopeMIME},
	{"status bad case", "/api/v0/status/ingesters/Repository", ""},
	{"status trailing slash", "/api/v0/status/ingesters/repository/", ""},
	{"status v1 alias", "/api/v1/status/ingesters/repository", ""},
	{"status with query", "/api/v0/status/ingesters/repository?ignored=1", ""},
	{"alias known", "/api/v0/ingesters/repository", ""},
	{"alias known envelope", "/api/v0/ingesters/repository", EnvelopeMIME},
	{"alias unknown", "/api/v0/ingesters/nope", ""},
	{"alias trailing slash", "/api/v0/ingesters/repository/", ""},
	{"alias v1 alias", "/api/v1/ingesters/repository", ""},
}

// TestStatusIngesterDetailParityVsLibraryStandalone is the
// hermetic differential proof against the standalone library mux.
func TestStatusIngesterDetailParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv, handler, core := statusServer(t, library, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range ingesterDetailParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestStatusIngesterDetailParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestStatusIngesterDetailParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv := NewServer(skeletonTestKey).WithStatusLibrary(library).WithStatusStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range ingesterDetailParityInputs {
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

// TestStatusIngesterDetailOnUsesNoDefaultClient pins zero
// default-client calls on the real-library serve. Not parallel:
// swaps DefaultTransport.
func TestStatusIngesterDetailOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := statusServer(t, library, true, nil)
	for _, in := range ingesterDetailParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
