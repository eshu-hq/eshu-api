// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-graph routes-callers flag-gated lane (satellite
// eshu-hq/eshu-api#392): the flag, the OFF rollback, the zero-core
// census claim, the ON success path over the REAL coreserve
// routes-callers mount on a scripted graph, and the unconfigured
// fail-closed shapes. The scripted graph answers one endpoint with
// no HANDLES_ROUTE handler edge, so the reference handler answers
// the exact 200 unsupported page, and the ON lane asserts byte
// parity with it (never an invented body). Content stays nil in
// every leg: the lane pins the degraded selector-only posture
// (canonical repository ids resolve without a store; aliases stay
// refused), and a nil Neo4j never reaches a mount — the builder
// returns nil instead. Gate matrix and core answer order ride the
// untouched code-graph wave gate.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// codeRouteCallersCanonicalBody is a valid routes-callers request
// naming a canonical repository id, the only selector class the
// dark lane resolves (Neo4j answers the route read; Content is
// nil). The endpoint exists but carries no HANDLES_ROUTE handler
// edge, so the lane answers the exact 200 unsupported page.
const codeRouteCallersCanonicalBody = `{"repo_id":"repo-payments","method":"GET","path":"/dynamic"}`

// routeCallersGraph is a scripted coreserve.GraphQuery: it answers
// the endpoint read with one endpoint row and the HANDLES_ROUTE
// handler read with no edge, and counts Run calls, so the lane
// tests pin two statements per call with zero core contact. Every
// call emits one Neo4j read span through the context recorder,
// mirroring the per-statement span the graphread adapter records
// on the production path; without a recorder the emission drops
// silently.
type routeCallersGraph struct {
	runs atomic.Int32
	err  error
}

func (g *routeCallersGraph) Run(ctx context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "routes-callers test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	if strings.Contains(cypher, "HANDLES_ROUTE") {
		return nil, nil
	}
	return []map[string]any{{
		"endpoint_id": "endpoint-1",
		"path":        "/dynamic",
		"repo_id":     "repo-payments",
	}}, nil
}

func (g *routeCallersGraph) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "routes-callers test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	return nil, nil
}

// codeRouteCallersDeps wires the canonical degraded deps for the
// lane: the scripted graph reader, nil Content (selector-only
// posture), the Neo4j backend the boot selects, and the production
// profile the capability gate requires.
func codeRouteCallersDeps(graph *routeCallersGraph) coreserve.CodeGraphDeps {
	return coreserve.CodeGraphDeps{
		GraphBackend: coreserve.GraphBackendNeo4j,
		Neo4j:        graph,
		Profile:      coreserve.QueryProfile("production"),
	}
}

// codeRouteCallersLaneHandler builds the lane handler exactly the
// way the boot will: through the codeRouteCallersHandler builder
// over the scripted graph. A nil builder result fails the test
// immediately.
func codeRouteCallersLaneHandler(t *testing.T, graph *routeCallersGraph) http.Handler {
	t.Helper()
	handler := codeRouteCallersHandler(coreserve.GraphBackendNeo4j, codeRouteCallersDeps(graph))
	if handler == nil {
		t.Fatal("codeRouteCallersHandler over a scripted graph returned nil, want the mounted lane")
	}
	return handler
}

// codeRouteCallersServer builds a server with the lane ON over
// handler, a live stub core, and a counting transport, returning
// the wave-faithful test lane: the untouched code-graph read gate
// in front of the flag switch under the native instrumented
// middleware. A nil handler leaves the lane unconfigured.
func codeRouteCallersServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeRouteCallersCompute(true)
	if handler != nil {
		srv.WithCodeRouteCallersHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	lane := http.NewServeMux()
	routed := srv.instrumented(viaNative, srv.codeGraphReadGate(http.HandlerFunc(srv.serveCodeRouteCallersRouted)))
	lane.Handle("POST "+codeRouteCallersPath, routed)
	lane.Handle("POST "+codeRouteCallersPath+"/", routed)
	return srv, lane, core, counter
}

// codeRouteCallersReferenceAnswer is what the pinned coreserve
// routes-callers handler writes for body when mounted directly,
// with core's shared principal injected the way the local lane
// injects it.
func codeRouteCallersReferenceAnswer(t *testing.T, body, accept string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeRouteCallers(mux, codeRouteCallersDeps(&routeCallersGraph{})); err != nil {
		t.Fatalf("MountCodeRouteCallers: %v", err)
	}
	req := codeFlowCfgRequest(codeRouteCallersPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// TestCodeRouteCallersComputeFlagParses pins the flag forms and
// that no sibling flag (including the flow lanes') enables this
// lane.
func TestCodeRouteCallersComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeRouteCallersComputeEnvVar != "ESHU_API_CODE_GRAPH_ROUTES_CALLERS_COMPUTE" {
		t.Fatalf("flag name = %q", CodeRouteCallersComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeRouteCallersComputeEnabled(func(key string) string {
			if key == CodeRouteCallersComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, CodeFlowTaintPathComputeEnvVar, CodeFlowReachingDefComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeRouteCallersComputeEnabled(only) {
			t.Errorf("%s must not enable the routes-callers lane", sibling)
		}
	}
	t.Setenv(CodeRouteCallersComputeEnvVar, "")
	if CodeRouteCallersComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeRouteCallersCensus is the static half of the zero-core
// claim for the routes-callers ON lane.
func TestCodeRouteCallersCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/routes/callers", Handler: "Server.serveCodeRouteCallersLocal", Credential: "shared-key"},
	})
}

// TestCodeRouteCallersOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve routes-callers
// handler in both negotiated shapes, two graph statements per call
// (the endpoint read plus the HANDLES_ROUTE handler read), and no
// core contact. The scripted graph carries an endpoint with no
// handler edge, so the reference answer is the exact 200
// unsupported page — asserted here, not invented.
func TestCodeRouteCallersOnServesLocally(t *testing.T) {
	t.Parallel()

	graph := &routeCallersGraph{}
	_, lane, core, counter := codeRouteCallersServer(t, codeRouteCallersLaneHandler(t, graph), nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeRouteCallersPath, ""},
		{codeRouteCallersPath, EnvelopeMIME},
	} {
		want := codeRouteCallersReferenceAnswer(t, codeRouteCallersCanonicalBody, tc.accept)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"status":"unsupported"`) {
			t.Fatalf("reference answer = %d %q, want a 200 unsupported page", want.Code, want.Body.String())
		}
		before := graph.runs.Load()
		rec := httptest.NewRecorder()
		lane.ServeHTTP(rec, codeFlowCfgRequest(tc.target, codeRouteCallersCanonicalBody, tc.accept))
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := graph.runs.Load() - before; got != 2 {
			t.Errorf("%s: graph statements = %d, want 2", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "routes-callers ON success")

	slash := httptest.NewRecorder()
	lane.ServeHTTP(slash, codeFlowCfgRequest(codeRouteCallersPath+"/", codeRouteCallersCanonicalBody, ""))
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeRouteCallersOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeRouteCallersOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	graph := &routeCallersGraph{}
	srv, lane, core, counter := codeRouteCallersServer(t, codeRouteCallersLaneHandler(t, graph), nil)
	srv.WithCodeRouteCallersCompute(false)

	off := httptest.NewRecorder()
	lane.ServeHTTP(off, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, ""))
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || graph.runs.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, graph statements %d; want 1, 1, 0", core.hits, counter.Calls(), graph.runs.Load())
	}

	srv.WithCodeRouteCallersCompute(true)
	on := httptest.NewRecorder()
	lane.ServeHTTP(on, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, ""))
	if on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeRouteCallersCompute(false)
	back := httptest.NewRecorder()
	lane.ServeHTTP(back, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, ""))
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || graph.runs.Load() != 2 {
		t.Errorf("rollback = %d %q (core hits %d, graph statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, graph.runs.Load())
	}
}

// TestCodeRouteCallersOnUnconfiguredFailsClosed pins the
// unconfigured shape: no handler answers the dest permanent 503
// with zero core contact. A nil graph reader never reaches a mount
// at all — the builder refuses it
// (TestCodeRouteCallersBuilderRefusesNilReader) — so there is no
// literal-nil-reader leg here by design.
func TestCodeRouteCallersOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, lane, core, _ := codeRouteCallersServer(t, nil, nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}
}

// TestCodeRouteCallersBuilderRefusesNilReader pins the satellite
// rule the flow lanes do not need: routes-callers has no upstream
// nil-graph guard, so a nil Neo4j must never be dispatched into a
// mount. The builder returns nil, leaving the lane handler nil so
// flag-ON answers the dest local 503 instead of panicking or
// forwarding.
func TestCodeRouteCallersBuilderRefusesNilReader(t *testing.T) {
	t.Parallel()

	if got := codeRouteCallersHandler(coreserve.GraphBackendNeo4j, coreserve.CodeGraphDeps{}); got != nil {
		t.Errorf("nil Neo4j builder = %#v, want nil (never dispatch a nil reader)", got)
	}
	if got := codeRouteCallersHandler(coreserve.GraphBackendNeo4j, codeRouteCallersDeps(&routeCallersGraph{})); got == nil {
		t.Error("scripted-graph builder = nil, want the mounted lane")
	}
}

// TestCodeRouteCallersNilContentServesDegraded pins the
// Content-nil posture: with a canonical repository id the selector
// resolves without a store, both route reads still go through the
// forwarded graph reader (recorded), and the answer matches the
// direct mount byte for byte.
func TestCodeRouteCallersNilContentServesDegraded(t *testing.T) {
	t.Parallel()

	graph := &routeCallersGraph{}
	_, lane, _, _ := codeRouteCallersServer(t, codeRouteCallersLaneHandler(t, graph), nil)
	before := graph.runs.Load()
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, EnvelopeMIME))
	want := codeRouteCallersReferenceAnswer(t, codeRouteCallersCanonicalBody, EnvelopeMIME)
	if rec.Code != http.StatusOK || rec.Body.String() != want.Body.String() {
		t.Fatalf("nil-content = %d %q, want the direct-mount 200 %q", rec.Code, rec.Body.String(), want.Body.String())
	}
	if got := graph.runs.Load() - before; got != 2 {
		t.Fatalf("nil-content: graph statements = %d, want the 2 attempted route reads", got)
	}
}

// TestCodeRouteCallersGraphErrorStaysLocal pins the graph-failure
// shape: a failing graph reader answers locally (never a forward),
// with the same bytes the direct mount writes.
func TestCodeRouteCallersGraphErrorStaysLocal(t *testing.T) {
	t.Parallel()

	graph := &routeCallersGraph{err: errors.New("routes-callers probe: backend exploded")}
	_, lane, core, counter := codeRouteCallersServer(t, codeRouteCallersLaneHandler(t, graph), nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, EnvelopeMIME))

	direct := http.NewServeMux()
	if err := coreserve.MountCodeRouteCallers(direct, codeRouteCallersDeps(&routeCallersGraph{err: graph.err})); err != nil {
		t.Fatalf("MountCodeRouteCallers: %v", err)
	}
	req := codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, EnvelopeMIME)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	want := httptest.NewRecorder()
	direct.ServeHTTP(want, req)

	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("graph error = %d %q, want the direct-mount answer %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("graph error status = %d, want 500", rec.Code)
	}
	if core.hits != 0 {
		t.Errorf("graph error: core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "routes-callers graph error")
}

// TestCodeRouteCallersProofRead is the P-READ proof for the
// routes-callers lane: the shared-key ON success emits two Neo4j
// read spans from the scripted graph path and every leg has zero
// core-origin calls.
func TestCodeRouteCallersProofRead(t *testing.T) {
	t.Parallel()

	graph := &routeCallersGraph{}
	srv, lane, _, _ := codeRouteCallersServer(t, codeRouteCallersLaneHandler(t, graph), nil)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, lane)

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "routes-callers local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeRouteCallersPath, Credential: "valid", Body: codeRouteCallersCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 2, Max: 2}},
		},
		{
			Name: "routes-callers denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeRouteCallersPath, Credential: "missing", Body: codeRouteCallersCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeRouteCallersBudgetExpiryAnswersRetryable503 pins the
// lane's own budget message: a library that returns without writing
// after the request budget expired gets the retryable 503 carrying
// the routes-callers fixed message, and files local_retryable_503.
// An already-expired parent context makes the budget expire
// deterministically.
func TestCodeRouteCallersBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeRouteCallersServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeRouteCallersLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeRouteCallersBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the routes-callers budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_graph"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_graph native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeRouteCallersUnconfiguredMessageText pins the lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestCodeRouteCallersUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, lane, _, _ := codeRouteCallersServer(t, nil, nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-graph routes-callers compute is not configured") {
		t.Errorf("no handler body = %q, want the routes-callers unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "taint-path compute is not configured") ||
		strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeRouteCallersDenyBranch pins the family authorizer deny on
// the routes-callers lane: the documented 403 with zero graph
// statements and zero core contact (reached only through the As
// seam today, as on the flow lanes).
func TestCodeRouteCallersDenyBranch(t *testing.T) {
	t.Parallel()

	graph := &routeCallersGraph{}
	srv, _, core, _ := codeRouteCallersServer(t, codeRouteCallersLaneHandler(t, graph), nil)
	rec := httptest.NewRecorder()
	srv.serveCodeRouteCallersLocalAs(rec, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeGraphFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if graph.runs.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: graph statements %d core hits %d, want 0 and 0", graph.runs.Load(), core.hits)
	}
}

// TestCodeRouteCallersOnFilesLocalOutcome pins the dispatch filing
// for the ON success: local_ok on the native lane, core_ok zero.
func TestCodeRouteCallersOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	graph := &routeCallersGraph{}
	tel := NewTelemetry(nil)
	_, lane, _, _ := codeRouteCallersServer(t, codeRouteCallersLaneHandler(t, graph), tel)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeRouteCallersPath, codeRouteCallersCanonicalBody, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("ON = %d %q, want 200", rec.Code, rec.Body.String())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_graph"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_graph native local_ok = %d, want 1", got)
	}
	if got := snap.dispatches["code_graph"][viaNative][outcomeCoreOK]; got != 0 {
		t.Errorf("code_graph native core_ok = %d, want 0", got)
	}
}
