// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #289 differential parity (eshu-hq/eshu-api#289): dest
// flag-ON vs the pinned library mux standalone, and vs the flag-OFF
// forward from a core origin that IS that mux. Both muxes are DB nil
// here, so the list answers its static shape identically; enriched
// data parity over the least-privilege reader role is the live
// proof in cmd/eshu-api/status_ingesters_live_test.go.

import (
	"net/http"
	"strings"
	"testing"
)

var ingestersParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"status plain", "/api/v0/status/ingesters", ""},
	{"status envelope", "/api/v0/status/ingesters", EnvelopeMIME},
	{"status trailing slash", "/api/v0/status/ingesters/", ""},
	{"status v1 alias", "/api/v1/status/ingesters", ""},
	{"alias plain", "/api/v0/ingesters", ""},
	{"alias envelope", "/api/v0/ingesters", EnvelopeMIME},
	{"alias trailing slash", "/api/v0/ingesters/", ""},
	{"alias v1 alias", "/api/v1/ingesters", ""},
	{"alias with query", "/api/v0/ingesters?ignored=1", ""},
}

// TestStatusIngestersParityVsLibraryStandalone is the hermetic
// differential proof against the standalone library mux. The mux is
// DB nil, so this also executes the census DB-nil claim: the list
// answers the static 200 on both spellings.
func TestStatusIngestersParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	standaloneLibrary := supplyChainLibraryMux(t)
	srv, handler, core := statusServer(t, library, false, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, standaloneLibrary)), DefaultV0Sunset)
	for _, in := range ingestersParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}

	// The success leg really is the static list, not a stub: the
	// repository ingester with its aliases, no enrichment fields.
	rec := serveScannerIdentical(handler, "/api/v0/status/ingesters", "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"name":"repository"`) || !strings.Contains(body, `"count":1`) {
		t.Errorf("DB-nil list = %d %.200q, want the static 200", rec.Code, body)
	}
	if strings.Contains(body, "queue_outstanding") {
		t.Errorf("DB-nil list = %.200q, enrichment must be absent without a reader", body)
	}
}

// TestStatusIngestersParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestStatusIngestersParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	standaloneLibrary := supplyChainLibraryMux(t)
	srv := NewServer(skeletonTestKey).WithStatusLibrary(library)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, standaloneLibrary)), DefaultV0Sunset)
	for _, in := range ingestersParityInputs {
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

// TestStatusDBNilMuxSpotCheckNeedsStore500s executes the census
// gate-design evidence against the real pinned library with DB nil:
// the ingesters list answers its static 200, while the store-backed
// spot-checks (pipeline, ingester detail) answer the library's own
// read-failed 500. That 500 is exactly what the seam's needsStore
// gate exists to keep off the dest surface for every later leaf.
func TestStatusDBNilMuxSpotCheckNeedsStore500s(t *testing.T) {
	t.Parallel()

	library := supplyChainLibraryMux(t)
	if rec := serveScannerIdentical(library, "/api/v0/status/ingesters", ""); rec.Code != http.StatusOK {
		t.Errorf("DB-nil list = %d %q, want the static 200", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct{ target, detail string }{
		{"/api/v0/status/pipeline", "pipeline status read failed"},
		{"/api/v0/status/ingesters/repository", "ingester status read failed"},
		{"/api/v0/status/collectors", "collector status read failed"},
		{"/api/v0/collectors", "collector status read failed"},
		{"/api/v0/status/collector-readiness", "collector readiness status read failed"},
		{"/api/v0/collector-readiness", "collector readiness status read failed"},
		{"/api/v0/status/freshness-causality", "freshness causality status read failed"},
		{"/api/v0/status/semantic-extraction", "semantic extraction status read failed"},
		{"/api/v0/status/operations", "operations status read failed"},
		{"/api/v0/status/operator-control-plane", "operator control plane status read failed"},
		{"/api/v0/status/governance", "governance status read failed"},
	} {
		rec := serveScannerIdentical(library, tc.target, "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.detail) {
			t.Errorf("DB-nil %s = %d %q, want the library 500 %q", tc.target, rec.Code, rec.Body.String(), tc.detail)
		}
	}
}

// TestStatusIngestersOnUsesNoDefaultClient pins zero default-client
// calls on the real-library serve. Not parallel: swaps
// DefaultTransport.
func TestStatusIngestersOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := supplyChainLibraryMux(t)
	_, handler, core := statusServer(t, library, false, nil)
	for _, in := range ingestersParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
