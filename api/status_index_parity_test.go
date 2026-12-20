// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #288 differential parity (eshu-hq/eshu-api#288): dest
// flag-ON store+graph-ready vs the pinned library mux standalone,
// and vs the flag-OFF D6 forward from a core origin that IS that
// mux, on both spellings. Both muxes are DB nil here with a canned
// fake graph, so the snapshot leg answers the library's index 500
// identically on both sides before any graph statement runs — this
// suite proves the seam adds no byte; data parity over the
// least-privilege reader role and a live graph is the proof in
// cmd/eshu-api/status_index_live_test.go. The file also carries
// the PR5 graph-neutrality differential: every already-flipped
// status spelling served through graph-nil and graph-carrying
// muxes must answer byte-identically, and the graph-free routes
// must emit zero graph statements.

import (
	"net/http"
	"strings"
	"testing"
)

var indexParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"index plain", "/api/v0/status/index", ""},
	{"index envelope", "/api/v0/status/index", EnvelopeMIME},
	{"alias plain", "/api/v0/index-status", ""},
	{"alias envelope", "/api/v0/index-status", EnvelopeMIME},
	{"index trailing slash", "/api/v0/status/index/", ""},
	{"alias trailing slash", "/api/v0/index-status/", ""},
	{"index v1", "/api/v1/status/index", ""},
	{"alias v1", "/api/v1/index-status", ""},
	{"index with query", "/api/v0/status/index?ignored=1", ""},
}

// TestStatusIndexParityVsLibraryStandalone is the hermetic
// differential proof against the standalone library mux.
func TestStatusIndexParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	graph := newStatusFakeGraph()
	library := statusGraphLibraryMux(t, graph)
	srv, handler, core := statusGraphServer(t, library, true, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range indexParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	if graph.callCount() != 0 {
		t.Errorf("graph calls at DB nil = %d, want 0 (snapshot leg first)", graph.callCount())
	}
}

// TestStatusIndexParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestStatusIndexParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := statusGraphLibraryMux(t, newStatusFakeGraph())
	srv := NewServer(skeletonTestKey).WithStatusLibrary(library).WithStatusStoreReady(true).WithStatusGraphReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range indexParityInputs {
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

// TestStatusIndexOnUsesNoDefaultClient pins zero default-client
// calls on the real-library serve. Not parallel: swaps
// DefaultTransport.
func TestStatusIndexOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := statusGraphLibraryMux(t, newStatusFakeGraph())
	_, handler, core := statusGraphServer(t, library, true, true, nil)
	for _, in := range indexParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestStatusIndexDBNilMux500 executes the census DB-nil verdict
// against the real pinned library with a graph attached: the
// snapshot leg answers its index 500 before the graph count, the
// shape the store gate keeps off the dest surface.
func TestStatusIndexDBNilMux500(t *testing.T) {
	t.Parallel()

	graph := newStatusFakeGraph()
	library := statusGraphLibraryMux(t, graph)
	for _, target := range indexTargets {
		rec := serveScannerIdentical(library, target, "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "index status read failed") {
			t.Errorf("DB-nil %s = %d %q, want the library 500", target, rec.Code, rec.Body.String())
		}
	}
	if graph.callCount() != 0 {
		t.Errorf("graph calls = %d, want 0 before the snapshot leg", graph.callCount())
	}
}

// flippedStatusSpellings is every status spelling the seam has
// flipped through PR5, graph leaves included.
var flippedStatusSpellings = []string{
	"/api/v0/status/ingesters",
	"/api/v0/ingesters",
	"/api/v0/status/collectors",
	"/api/v0/collectors",
	"/api/v0/status/ingesters/repository",
	"/api/v0/status/pipeline",
	"/api/v0/status/collector-readiness",
	"/api/v0/status/freshness-causality",
	"/api/v0/status/semantic-extraction",
	"/api/v0/status/operations",
	"/api/v0/status/operator-control-plane",
	"/api/v0/status/governance",
	"/api/v0/status/hosted-readiness",
	"/api/v0/status/index",
	"/api/v0/index-status",
}

// TestStatusGraphMuxNeutralForFlippedRoutes is the PR5 neutrality
// differential: the non-nil Graph a ready boot puts on the shared
// status mux fans out to every graph-backed handler the library
// builds, so this pins that it changes no flipped route's bytes.
// Each spelling is served through a dest whose library is a real
// DB-nil mux with Graph nil (the landed shape) and the same mux
// with Graph attached (the ready shape): answers must be
// byte-identical, and the attached graph must receive zero calls
// (at DB nil every handler stops at its snapshot/store leg, so
// any graph statement at all would be a fan-out surprise). The
// store-ready live half rides the standing live suites plus the
// PR5 live neutrality leg in cmd/eshu-api.
func TestStatusGraphMuxNeutralForFlippedRoutes(t *testing.T) {
	t.Parallel()

	plain := statusGraphLibraryMux(t, nil)
	_, plainHandler, plainCore := statusGraphServer(t, plain, true, true, nil)

	graph := newStatusFakeGraph()
	withGraph := statusGraphLibraryMux(t, graph)
	_, graphHandler, graphCore := statusGraphServer(t, withGraph, true, true, nil)

	for _, target := range flippedStatusSpellings {
		want := serveScannerIdentical(plainHandler, target, "")
		got := serveScannerIdentical(graphHandler, target, "")
		assertScannerParity(t, target, got, want)
	}
	if plainCore.hits != 0 || graphCore.hits != 0 {
		t.Errorf("core hits plain=%d graph=%d, want 0/0", plainCore.hits, graphCore.hits)
	}
	if graph.callCount() != 0 {
		t.Errorf("graph calls = %d, want 0: no flipped route may emit graph statements at DB nil", graph.callCount())
	}
}
