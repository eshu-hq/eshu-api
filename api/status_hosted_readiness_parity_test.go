// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #287 differential parity (eshu-hq/eshu-api#287): dest
// flag-ON store+graph-ready vs the pinned library mux standalone,
// and vs the flag-OFF W8a forward from a core origin that IS that
// mux. Both muxes are DB nil here with a canned fake graph, so
// the snapshot leg answers the library's hosted-readiness 500
// identically on both sides before any graph statement runs —
// this suite proves the seam adds no byte and that the snapshot
// leg precedes the graph legs; data parity over the
// least-privilege reader role and a live graph is the proof in
// cmd/eshu-api/status_hosted_readiness_live_test.go.

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// statusFakeGraph is a canned coreserve.GraphQuery for hermetic
// status mux builds: it records every statement and answers the
// census counts. The statement texts it switches on are the
// adapter's own constants where exported and reviewed literals
// otherwise, so an upstream census drift shows up as an unanswered
// (recorded) statement, not a silent pass.
type statusFakeGraph struct {
	mu       sync.Mutex
	count    int64
	byState  []map[string]any
	pageRows []map[string]any
	calls    []statusFakeGraphCall
}

// statusFakeGraphCall is one recorded graph call.
type statusFakeGraphCall struct {
	single bool
	cypher string
	params map[string]any
}

func (g *statusFakeGraph) record(single bool, cypher string, params map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, statusFakeGraphCall{single: single, cypher: cypher, params: params})
}

func (g *statusFakeGraph) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.calls)
}

// Run answers the by-state rows or an exhausted Detect page.
func (g *statusFakeGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.record(false, cypher, params)
	if strings.Contains(cypher, "evidence_source AS src") {
		return g.byState, nil
	}
	return g.pageRows, nil
}

// RunSingle answers the canned repository count.
func (g *statusFakeGraph) RunSingle(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
	g.record(true, cypher, params)
	return map[string]any{"count": g.count}, nil
}

// newStatusFakeGraph returns a fake graph whose counts are
// non-vacuous (3 repositories: 2 indexed, 1 stub) and whose Detect
// page is exhausted.
func newStatusFakeGraph() *statusFakeGraph {
	return &statusFakeGraph{
		count: 3,
		byState: []map[string]any{
			{"src": "projector/canonical", "count": int64(2)},
			{"src": "stub", "count": int64(1)},
		},
	}
}

// statusGraphLibraryMux builds the pinned library mux the way the
// PR5 boot does on the ready arm: shared key, enforcement
// configured, the governance posture from the environment, Graph
// set and GraphBackend the neo4j config value, GraphVerify and
// GraphDriven at their zero values. A nil graph keeps today's
// graph-less mux.
func statusGraphLibraryMux(t *testing.T, graph coreserve.GraphQuery) http.Handler {
	t.Helper()
	deps := coreserve.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
	}
	if graph != nil {
		deps.Graph = graph
		deps.GraphBackend = coreserve.GraphBackend(graphread.RequiredBackend)
	}
	mux, err := coreserve.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

var hostedReadinessParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"plain", "/api/v0/status/hosted-readiness", ""},
	{"envelope", "/api/v0/status/hosted-readiness", EnvelopeMIME},
	{"trailing slash", "/api/v0/status/hosted-readiness/", ""},
	{"v1 alias", "/api/v1/status/hosted-readiness", ""},
	{"text format", "/api/v0/status/hosted-readiness?format=text", ""},
	{"with query", "/api/v0/status/hosted-readiness?ignored=1", ""},
}

// TestStatusHostedReadinessParityVsLibraryStandalone is the
// hermetic differential proof against the standalone library mux.
func TestStatusHostedReadinessParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	graph := newStatusFakeGraph()
	library := statusGraphLibraryMux(t, graph)
	srv, handler, core := statusGraphServer(t, library, true, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range hostedReadinessParityInputs {
		want := serveScannerIdentical(standalone, in.target, in.accept)
		got := serveScannerIdentical(handler, in.target, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	// The DB-nil snapshot leg fails before any graph statement:
	// the graph legs are ordered after the store leg, which is
	// why needsStore and needsGraph are both boot gates.
	if graph.callCount() != 0 {
		t.Errorf("graph calls at DB nil = %d, want 0 (snapshot leg first)", graph.callCount())
	}
}

// TestStatusHostedReadinessParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestStatusHostedReadinessParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := statusGraphLibraryMux(t, newStatusFakeGraph())
	srv := NewServer(skeletonTestKey).WithStatusLibrary(library).WithStatusStoreReady(true).WithStatusGraphReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range hostedReadinessParityInputs {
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

// TestStatusHostedReadinessOnUsesNoDefaultClient pins zero
// default-client calls on the real-library serve. Not parallel:
// swaps DefaultTransport.
func TestStatusHostedReadinessOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := statusGraphLibraryMux(t, newStatusFakeGraph())
	_, handler, core := statusGraphServer(t, library, true, true, nil)
	for _, in := range hostedReadinessParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestStatusHostedReadinessDBNilMux500 executes the census
// DB-nil verdict against the real pinned library with a graph
// attached: the snapshot leg answers its hosted-readiness 500
// before the graph is read, the shape the store gate keeps off
// the dest surface.
func TestStatusHostedReadinessDBNilMux500(t *testing.T) {
	t.Parallel()

	graph := newStatusFakeGraph()
	library := statusGraphLibraryMux(t, graph)
	rec := serveScannerIdentical(library, "/api/v0/status/hosted-readiness", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "hosted readiness status read failed") {
		t.Errorf("DB-nil hosted-readiness = %d %q, want the library 500", rec.Code, rec.Body.String())
	}
	if graph.callCount() != 0 {
		t.Errorf("graph calls = %d, want 0 before the snapshot leg", graph.callCount())
	}
}
