// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #291 differential parity (eshu-hq/eshu-api#291): dest
// flag-ON store-ready vs the pinned library mux standalone, and
// vs the flag-OFF forward from a core origin that IS that mux.
// Both muxes are DB nil here, so the store legs answer the
// library's operations 500 identically on both sides (the
// handler's live-activity 200 is unreachable under the
// mux) — this suite proves the seam adds no byte; data parity
// over the least-privilege reader role is the live proof in
// cmd/eshu-api/status_operations_live_test.go.

import (
	"net/http"
	"strings"
	"testing"
)

var operationsParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"plain", "/api/v0/status/operations", ""},
	{"envelope", "/api/v0/status/operations", EnvelopeMIME},
	{"trailing slash", "/api/v0/status/operations/", ""},
	{"v1 alias", "/api/v1/status/operations", ""},
	{"v1 envelope", "/api/v1/status/operations", EnvelopeMIME},
	{"with query", "/api/v0/status/operations?ignored=1", ""},
	{"limit min", "/api/v0/status/operations?limit=1", ""},
	{"limit max", "/api/v0/status/operations?limit=500", ""},
	{"limit zero", "/api/v0/status/operations?limit=0", ""},
	{"limit over max", "/api/v0/status/operations?limit=501", ""},
	{"limit non-numeric", "/api/v0/status/operations?limit=abc", ""},
	{"limit bad envelope", "/api/v0/status/operations?limit=0", EnvelopeMIME},
}

// TestStatusOperationsParityVsLibraryStandalone is the
// hermetic differential proof against the standalone library
// mux.
func TestStatusOperationsParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv, handler, core := statusServer(t, library, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range operationsParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestStatusOperationsParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestStatusOperationsParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	srv := NewServer(skeletonTestKey).WithStatusLibrary(library).WithStatusStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range operationsParityInputs {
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

// TestStatusOperationsOnUsesNoDefaultClient pins zero
// default-client calls on the real-library serve. Not parallel:
// swaps DefaultTransport.
func TestStatusOperationsOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := statusServer(t, library, true, nil)
	for _, in := range operationsParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestStatusOperationsLimitMatrixPins400BeforeStore pins the
// handler's limit contract through dest against the real pinned
// library: an out-of-range or non-numeric limit answers the
// library 400 before any store read (so it fires even on this
// DB-nil mux), while an in-range limit reaches the snapshot leg
// and answers its read-failed 500 here. Either way zero core.
func TestStatusOperationsLimitMatrixPins400BeforeStore(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	_, handler, core := statusServer(t, library, true, nil)
	for _, tc := range []struct {
		target string
		want   int
		body   string
	}{
		{"/api/v0/status/operations?limit=0", http.StatusBadRequest, "limit must be between 1 and 500"},
		{"/api/v0/status/operations?limit=501", http.StatusBadRequest, "limit must be between 1 and 500"},
		{"/api/v0/status/operations?limit=abc", http.StatusBadRequest, "limit must be between 1 and 500"},
		{"/api/v0/status/operations?limit=-1", http.StatusBadRequest, "limit must be between 1 and 500"},
		{"/api/v0/status/operations?limit=1", http.StatusInternalServerError, "operations status read failed"},
		{"/api/v0/status/operations?limit=500", http.StatusInternalServerError, "operations status read failed"},
		{"/api/v0/status/operations", http.StatusInternalServerError, "operations status read failed"},
	} {
		rec := serveScanner(handler, tc.target, "")
		if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s = %d %q, want %d naming %q", tc.target, rec.Code, rec.Body.String(), tc.want, tc.body)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
