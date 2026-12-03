// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-graph call-graph-metrics flag-gated lane (satellite
// eshu-hq/eshu-api#374): the flag, the OFF rollback, the zero-core
// census claim, the ON success path over the REAL coreserve metrics
// mount on a scripted graph, and the unconfigured fail-closed
// shapes. The scripted graph answers one empty edge scan; the ON
// lane asserts byte parity with the direct mount (never an invented
// body). Content stays nil in every leg (canonical ids resolve,
// aliases stay refused), and a nil Neo4j never reaches a mount.
// Gate matrix and core answer order ride the untouched wave gate.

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

// codeCallGraphMetricsCanonicalBody is a valid metrics request
// naming a canonical repository id, the only selector class the dark
// lane resolves (Neo4j answers the edge read; Content is nil).
const codeCallGraphMetricsCanonicalBody = `{"repo_id":"repository:r_payments","metric_type":"hub_functions"}`

// codeCallGraphMetricsAliasBody is the alias variant: without the
// forwarded content catalog the alias cannot resolve, so the lane
// refuses it exactly the way the direct mount does.
const codeCallGraphMetricsAliasBody = `{"repo_id":"payments","metric_type":"hub_functions"}`

// callGraphMetricsGraph is a scripted coreserve.GraphQuery: it
// answers the edge scan with no edges and counts Run calls, so the
// lane tests pin one statement per call with zero core contact.
// Every call emits one Neo4j read span through the context recorder,
// mirroring the per-statement span the graphread adapter records on
// the production path; without a recorder the emission drops
// silently.
type callGraphMetricsGraph struct {
	runs atomic.Int32
	rows []map[string]any
	err  error
}

// callGraphMetricsEmptyGraph answers one empty edge scan, the
// smallest fixture that still exercises the metrics edge read.
func callGraphMetricsEmptyGraph() *callGraphMetricsGraph {
	return &callGraphMetricsGraph{rows: []map[string]any{}}
}

func (g *callGraphMetricsGraph) Run(ctx context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "call-graph-metrics test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	return g.rows, nil
}

func (g *callGraphMetricsGraph) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "call-graph-metrics test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	if len(g.rows) == 0 {
		return nil, nil
	}
	return g.rows[0], nil
}

// codeCallGraphMetricsDeps wires the canonical degraded deps for the
// lane: the scripted graph reader, nil Content (selector-only
// posture), the Neo4j backend the boot selects, and the production
// profile the capability gate requires.
func codeCallGraphMetricsDeps(graph *callGraphMetricsGraph) coreserve.CodeGraphDeps {
	return coreserve.CodeGraphDeps{
		GraphBackend: coreserve.GraphBackendNeo4j,
		Neo4j:        graph,
		Profile:      coreserve.QueryProfile("production"),
	}
}

// codeCallGraphMetricsLaneHandler builds the lane handler exactly
// the way the boot will: through the codeCallGraphMetricsHandler
// builder over the scripted graph. A nil builder result fails the
// test immediately.
func codeCallGraphMetricsLaneHandler(t *testing.T, graph *callGraphMetricsGraph) http.Handler {
	t.Helper()
	handler := codeCallGraphMetricsHandler(coreserve.GraphBackendNeo4j, codeCallGraphMetricsDeps(graph))
	if handler == nil {
		t.Fatal("codeCallGraphMetricsHandler over a scripted graph returned nil, want the mounted lane")
	}
	return handler
}

// codeCallGraphMetricsServer builds a server with the lane ON over
// handler, a live stub core, and a counting transport, returning the
// wave-faithful test lane: the untouched code-graph read gate in
// front of the flag switch under the native instrumented
// middleware. A nil handler leaves the lane unconfigured.
func codeCallGraphMetricsServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeCallGraphMetricsCompute(true)
	if handler != nil {
		srv.WithCodeCallGraphMetricsHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	lane := http.NewServeMux()
	routed := srv.instrumented(viaNative, srv.codeGraphReadGate(http.HandlerFunc(srv.serveCodeCallGraphMetricsRouted)))
	lane.Handle("POST "+codeCallGraphMetricsPath, routed)
	lane.Handle("POST "+codeCallGraphMetricsPath+"/", routed)
	return srv, lane, core, counter
}

// codeCallGraphMetricsReferenceAnswer is what the pinned coreserve
// metrics handler writes for body when mounted directly, with core's
// shared principal injected the way the local lane injects it.
func codeCallGraphMetricsReferenceAnswer(t *testing.T, body, accept string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeCallGraphMetrics(mux, codeCallGraphMetricsDeps(callGraphMetricsEmptyGraph())); err != nil {
		t.Fatalf("MountCodeCallGraphMetrics: %v", err)
	}
	req := codeFlowCfgRequest(codeCallGraphMetricsPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// TestCodeCallGraphMetricsComputeFlagParses pins the flag forms and
// that no sibling flag (including the flow lanes' and the other
// graph lanes' flags) enables this lane.
func TestCodeCallGraphMetricsComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeCallGraphMetricsComputeEnvVar != "ESHU_API_CODE_GRAPH_CALL_GRAPH_METRICS_COMPUTE" {
		t.Fatalf("flag name = %q", CodeCallGraphMetricsComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeCallGraphMetricsComputeEnabled(func(key string) string {
			if key == CodeCallGraphMetricsComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, CodeFlowTaintPathComputeEnvVar, CodeFlowReachingDefComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar, "ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPUTE"} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeCallGraphMetricsComputeEnabled(only) {
			t.Errorf("%s must not enable the call-graph-metrics lane", sibling)
		}
	}
	t.Setenv(CodeCallGraphMetricsComputeEnvVar, "")
	if CodeCallGraphMetricsComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeCallGraphMetricsCensus is the static half of the zero-core
// claim for the call-graph-metrics ON lane.
func TestCodeCallGraphMetricsCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/call-graph/metrics", Handler: "Server.serveCodeCallGraphMetricsLocal", Credential: "shared-key"},
	})
}

// TestCodeCallGraphMetricsOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve metrics handler
// in both negotiated shapes, one graph statement per call, and no
// core contact. The scripted graph carries no edges, so the
// reference answer is the exact empty-metrics page — asserted here,
// not invented.
func TestCodeCallGraphMetricsOnServesLocally(t *testing.T) {
	t.Parallel()

	graph := callGraphMetricsEmptyGraph()
	_, lane, core, counter := codeCallGraphMetricsServer(t, codeCallGraphMetricsLaneHandler(t, graph), nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeCallGraphMetricsPath, ""},
		{codeCallGraphMetricsPath, EnvelopeMIME},
	} {
		want := codeCallGraphMetricsReferenceAnswer(t, codeCallGraphMetricsCanonicalBody, tc.accept)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"metric_type"`) {
			t.Fatalf("reference answer = %d %q, want a 200 metrics page", want.Code, want.Body.String())
		}
		before := graph.runs.Load()
		rec := httptest.NewRecorder()
		lane.ServeHTTP(rec, codeFlowCfgRequest(tc.target, codeCallGraphMetricsCanonicalBody, tc.accept))
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := graph.runs.Load() - before; got != 1 {
			t.Errorf("%s: graph statements = %d, want 1", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "call-graph-metrics ON success")

	slash := httptest.NewRecorder()
	lane.ServeHTTP(slash, codeFlowCfgRequest(codeCallGraphMetricsPath+"/", codeCallGraphMetricsCanonicalBody, ""))
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeCallGraphMetricsOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeCallGraphMetricsOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	graph := callGraphMetricsEmptyGraph()
	srv, lane, core, counter := codeCallGraphMetricsServer(t, codeCallGraphMetricsLaneHandler(t, graph), nil)
	srv.WithCodeCallGraphMetricsCompute(false)

	off := httptest.NewRecorder()
	lane.ServeHTTP(off, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, ""))
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || graph.runs.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, graph statements %d; want 1, 1, 0", core.hits, counter.Calls(), graph.runs.Load())
	}

	srv.WithCodeCallGraphMetricsCompute(true)
	on := httptest.NewRecorder()
	lane.ServeHTTP(on, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, ""))
	if on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeCallGraphMetricsCompute(false)
	back := httptest.NewRecorder()
	lane.ServeHTTP(back, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, ""))
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || graph.runs.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, graph statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, graph.runs.Load())
	}
}

// TestCodeCallGraphMetricsOnUnconfiguredFailsClosed pins the
// unconfigured shape: no handler answers the dest permanent 503 with
// zero core contact. A nil graph reader never reaches a mount at
// all — the builder refuses it
// (TestCodeCallGraphMetricsBuilderRefusesNilReader) — so there is
// no literal-nil-reader leg here by design.
func TestCodeCallGraphMetricsOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, lane, core, _ := codeCallGraphMetricsServer(t, nil, nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}
}

// TestCodeCallGraphMetricsBuilderRefusesNilReader pins the satellite
// rule the flow lanes do not need: the metrics seam has no upstream
// nil-graph guard, so a nil Neo4j must never be dispatched into a
// mount. The builder returns nil, leaving the lane handler nil so
// flag-ON answers the dest local 503 instead of panicking or
// forwarding.
func TestCodeCallGraphMetricsBuilderRefusesNilReader(t *testing.T) {
	t.Parallel()

	if got := codeCallGraphMetricsHandler(coreserve.GraphBackendNeo4j, coreserve.CodeGraphDeps{}); got != nil {
		t.Errorf("nil Neo4j builder = %#v, want nil (never dispatch a nil reader)", got)
	}
	if got := codeCallGraphMetricsHandler(coreserve.GraphBackendNeo4j, codeCallGraphMetricsDeps(callGraphMetricsEmptyGraph())); got == nil {
		t.Error("scripted-graph builder = nil, want the mounted lane")
	}
}

// TestCodeCallGraphMetricsNilContentServesDegraded pins the
// Content-nil posture: with a canonical repository id the selector
// resolves without a store and the answer matches the direct mount
// byte for byte, while the alias selector stays refused.
func TestCodeCallGraphMetricsNilContentServesDegraded(t *testing.T) {
	t.Parallel()

	graph := callGraphMetricsEmptyGraph()
	_, lane, _, _ := codeCallGraphMetricsServer(t, codeCallGraphMetricsLaneHandler(t, graph), nil)
	before := graph.runs.Load()
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, EnvelopeMIME))
	want := codeCallGraphMetricsReferenceAnswer(t, codeCallGraphMetricsCanonicalBody, EnvelopeMIME)
	if rec.Code != http.StatusOK || rec.Body.String() != want.Body.String() {
		t.Fatalf("nil-content = %d %q, want the direct-mount 200 %q", rec.Code, rec.Body.String(), want.Body.String())
	}
	if got := graph.runs.Load() - before; got != 1 {
		t.Fatalf("nil-content: graph statements = %d, want the 1 attempted edge read", got)
	}

	alias := httptest.NewRecorder()
	lane.ServeHTTP(alias, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsAliasBody, EnvelopeMIME))
	aliasWant := codeCallGraphMetricsReferenceAnswer(t, codeCallGraphMetricsAliasBody, EnvelopeMIME)
	if alias.Code != aliasWant.Code || alias.Body.String() != aliasWant.Body.String() {
		t.Fatalf("alias = %d %q, want the direct-mount answer %d %q", alias.Code, alias.Body.String(), aliasWant.Code, aliasWant.Body.String())
	}
	if alias.Code == http.StatusOK {
		t.Fatalf("alias = 200, want a selector refusal without the content catalog; body = %s", alias.Body.String())
	}
}

// TestCodeCallGraphMetricsGraphErrorStaysLocal pins the
// graph-failure shape: a failing graph reader answers locally (never
// a forward), with the same bytes the direct mount writes.
func TestCodeCallGraphMetricsGraphErrorStaysLocal(t *testing.T) {
	t.Parallel()

	graph := &callGraphMetricsGraph{err: errors.New("call-graph-metrics probe: backend exploded")}
	_, lane, core, counter := codeCallGraphMetricsServer(t, codeCallGraphMetricsLaneHandler(t, graph), nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, EnvelopeMIME))

	direct := http.NewServeMux()
	if err := coreserve.MountCodeCallGraphMetrics(direct, codeCallGraphMetricsDeps(&callGraphMetricsGraph{err: graph.err})); err != nil {
		t.Fatalf("MountCodeCallGraphMetrics: %v", err)
	}
	req := codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, EnvelopeMIME)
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
	counter.AssertZero(t, "call-graph-metrics graph error")
}

// TestCodeCallGraphMetricsProofRead is the P-READ proof for the
// call-graph-metrics lane: the shared-key ON success emits one
// Neo4j read span from the scripted graph path and every leg has
// zero core-origin calls.
func TestCodeCallGraphMetricsProofRead(t *testing.T) {
	t.Parallel()

	graph := callGraphMetricsEmptyGraph()
	srv, lane, _, _ := codeCallGraphMetricsServer(t, codeCallGraphMetricsLaneHandler(t, graph), nil)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, lane)

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "call-graph-metrics local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeCallGraphMetricsPath, Credential: "valid", Body: codeCallGraphMetricsCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "call-graph-metrics denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeCallGraphMetricsPath, Credential: "missing", Body: codeCallGraphMetricsCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeCallGraphMetricsBudgetExpiryAnswersRetryable503 pins the
// lane's own budget message: a library that returns without writing
// after the request budget expired gets the retryable 503 carrying
// the metrics fixed message, and files local_retryable_503. An
// already-expired parent context makes the budget expire
// deterministically.
func TestCodeCallGraphMetricsBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeCallGraphMetricsServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeCallGraphMetricsLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeCallGraphMetricsBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the metrics budget message with reason timeout", body)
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

// TestCodeCallGraphMetricsUnconfiguredMessageText pins the lane's
// own unconfigured-503 message text (not a sibling lane's).
func TestCodeCallGraphMetricsUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, lane, _, _ := codeCallGraphMetricsServer(t, nil, nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-graph call-graph-metrics compute is not configured") {
		t.Errorf("no handler body = %q, want the metrics unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "taint-path compute is not configured") ||
		strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeCallGraphMetricsDenyBranch pins the family authorizer deny
// on the metrics lane: the documented 403 with zero graph
// statements and zero core contact (reached only through the As seam
// today, as on the flow lanes).
func TestCodeCallGraphMetricsDenyBranch(t *testing.T) {
	t.Parallel()

	graph := callGraphMetricsEmptyGraph()
	srv, _, core, _ := codeCallGraphMetricsServer(t, codeCallGraphMetricsLaneHandler(t, graph), nil)
	rec := httptest.NewRecorder()
	srv.serveCodeCallGraphMetricsLocalAs(rec, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeGraphFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if graph.runs.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: graph statements %d core hits %d, want 0 and 0", graph.runs.Load(), core.hits)
	}
}

// TestCodeCallGraphMetricsOnFilesLocalOutcome pins the dispatch
// filing for the ON success: local_ok on the native lane, core_ok
// zero.
func TestCodeCallGraphMetricsOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	graph := callGraphMetricsEmptyGraph()
	tel := NewTelemetry(nil)
	_, lane, _, _ := codeCallGraphMetricsServer(t, codeCallGraphMetricsLaneHandler(t, graph), tel)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallGraphMetricsPath, codeCallGraphMetricsCanonicalBody, ""))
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
