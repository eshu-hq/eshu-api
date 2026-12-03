// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-graph call-chain flag-gated lane (satellite
// eshu-hq/eshu-api#372): the flag, the OFF rollback, the zero-core
// census claim, the ON success path over the REAL coreserve
// call-chain mount on a scripted graph, and the unconfigured
// fail-closed shapes. The scripted graph answers one empty chain at
// depth zero; the reference handler answers the exact empty-chains
// page, and the ON lane asserts byte parity with it (never an
// invented body). Content stays nil in every leg: the lane pins the
// degraded selector-only posture (canonical repository ids resolve
// without a store; aliases stay refused), and a nil Neo4j never
// reaches a mount — the builder returns nil instead. Gate matrix
// and core answer order ride the untouched code-graph wave gate.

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

// codeCallChainCanonicalBody is a valid call-chain request naming a
// canonical repository id, the only selector class the dark lane
// resolves (Neo4j answers the chain read; Content is nil).
const codeCallChainCanonicalBody = `{"start":"wrapper","end":"helper","repo_id":"repository:r_payments","max_depth":4}`

// callChainGraph is a scripted coreserve.GraphQuery: it answers the
// chain read with fixed rows and counts Run calls, so the lane tests
// pin one statement per call with zero core contact. Every call
// emits one Neo4j read span through the context recorder, mirroring
// the per-statement span the graphread adapter records on the
// production path; without a recorder the emission drops silently.
type callChainGraph struct {
	runs atomic.Int32
	rows []map[string]any
	err  error
}

// callChainEmptyGraph answers one empty chain at depth zero, the
// smallest fixture that still exercises the chain read.
func callChainEmptyGraph() *callChainGraph {
	return &callChainGraph{rows: []map[string]any{{"chain": []any{}, "depth": int64(0)}}}
}

func (g *callChainGraph) Run(ctx context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "call-chain test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	return g.rows, nil
}

func (g *callChainGraph) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "call-chain test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	if len(g.rows) == 0 {
		return nil, nil
	}
	return g.rows[0], nil
}

// codeCallChainDeps wires the canonical degraded deps for the lane:
// the scripted graph reader, nil Content (selector-only posture),
// the Neo4j backend the boot selects, and the production profile the
// capability gate requires.
func codeCallChainDeps(graph *callChainGraph) coreserve.CodeGraphDeps {
	return coreserve.CodeGraphDeps{
		GraphBackend: coreserve.GraphBackendNeo4j,
		Neo4j:        graph,
		Profile:      coreserve.QueryProfile("production"),
	}
}

// codeCallChainLaneHandler builds the lane handler exactly the way
// the boot will: through the codeCallChainHandler builder over the
// scripted graph. A nil builder result fails the test immediately.
func codeCallChainLaneHandler(t *testing.T, graph *callChainGraph) http.Handler {
	t.Helper()
	handler := codeCallChainHandler(coreserve.GraphBackendNeo4j, codeCallChainDeps(graph))
	if handler == nil {
		t.Fatal("codeCallChainHandler over a scripted graph returned nil, want the mounted lane")
	}
	return handler
}

// codeCallChainServer builds a server with the lane ON over handler,
// a live stub core, and a counting transport, returning the
// wave-faithful test lane: the untouched code-graph read gate in
// front of the flag switch under the native instrumented middleware.
// A nil handler leaves the lane unconfigured.
func codeCallChainServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeCallChainCompute(true)
	if handler != nil {
		srv.WithCodeCallChainHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	lane := http.NewServeMux()
	routed := srv.instrumented(viaNative, srv.codeGraphReadGate(http.HandlerFunc(srv.serveCodeCallChainRouted)))
	lane.Handle("POST "+codeCallChainPath, routed)
	lane.Handle("POST "+codeCallChainPath+"/", routed)
	return srv, lane, core, counter
}

// codeCallChainReferenceAnswer is what the pinned coreserve
// call-chain handler writes for body when mounted directly, with
// core's shared principal injected the way the local lane injects
// it.
func codeCallChainReferenceAnswer(t *testing.T, body, accept string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeCallChain(mux, codeCallChainDeps(callChainEmptyGraph())); err != nil {
		t.Fatalf("MountCodeCallChain: %v", err)
	}
	req := codeFlowCfgRequest(codeCallChainPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// TestCodeCallChainComputeFlagParses pins the flag forms and that no
// sibling flag (including the flow lanes' and the compare lane's
// future flag) enables this lane.
func TestCodeCallChainComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeCallChainComputeEnvVar != "ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPUTE" {
		t.Fatalf("flag name = %q", CodeCallChainComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeCallChainComputeEnabled(func(key string) string {
			if key == CodeCallChainComputeEnvVar {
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
		if CodeCallChainComputeEnabled(only) {
			t.Errorf("%s must not enable the call-chain lane", sibling)
		}
	}
	t.Setenv(CodeCallChainComputeEnvVar, "")
	if CodeCallChainComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeCallChainCensus is the static half of the zero-core claim
// for the call-chain ON lane.
func TestCodeCallChainCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/call-chain", Handler: "Server.serveCodeCallChainLocal", Credential: "shared-key"},
	})
}

// TestCodeCallChainOnServesLocally pins the ON success path: byte
// parity with the directly mounted coreserve call-chain handler in
// both negotiated shapes, one graph statement per call, and no core
// contact. The scripted graph carries an empty chain, so the
// reference answer is the exact empty-chains page — asserted here,
// not invented.
func TestCodeCallChainOnServesLocally(t *testing.T) {
	t.Parallel()

	graph := callChainEmptyGraph()
	_, lane, core, counter := codeCallChainServer(t, codeCallChainLaneHandler(t, graph), nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeCallChainPath, ""},
		{codeCallChainPath, EnvelopeMIME},
	} {
		want := codeCallChainReferenceAnswer(t, codeCallChainCanonicalBody, tc.accept)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"chains"`) {
			t.Fatalf("reference answer = %d %q, want a 200 chains page", want.Code, want.Body.String())
		}
		before := graph.runs.Load()
		rec := httptest.NewRecorder()
		lane.ServeHTTP(rec, codeFlowCfgRequest(tc.target, codeCallChainCanonicalBody, tc.accept))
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
	counter.AssertZero(t, "call-chain ON success")

	slash := httptest.NewRecorder()
	lane.ServeHTTP(slash, codeFlowCfgRequest(codeCallChainPath+"/", codeCallChainCanonicalBody, ""))
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeCallChainOffRollbackRelaysByteForByte pins the OFF lane and
// the exact rollback: flag off relays core bytes, ON answers
// locally, off again restores the same bytes.
func TestCodeCallChainOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	graph := callChainEmptyGraph()
	srv, lane, core, counter := codeCallChainServer(t, codeCallChainLaneHandler(t, graph), nil)
	srv.WithCodeCallChainCompute(false)

	off := httptest.NewRecorder()
	lane.ServeHTTP(off, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, ""))
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || graph.runs.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, graph statements %d; want 1, 1, 0", core.hits, counter.Calls(), graph.runs.Load())
	}

	srv.WithCodeCallChainCompute(true)
	on := httptest.NewRecorder()
	lane.ServeHTTP(on, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, ""))
	if on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeCallChainCompute(false)
	back := httptest.NewRecorder()
	lane.ServeHTTP(back, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, ""))
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || graph.runs.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, graph statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, graph.runs.Load())
	}
}

// TestCodeCallChainOnUnconfiguredFailsClosed pins the unconfigured
// shape: no handler answers the dest permanent 503 with zero core
// contact. A nil graph reader never reaches a mount at all — the
// builder refuses it (TestCodeCallChainBuilderRefusesNilReader) — so
// there is no literal-nil-reader leg here by design.
func TestCodeCallChainOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, lane, core, _ := codeCallChainServer(t, nil, nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}
}

// TestCodeCallChainBuilderRefusesNilReader pins the satellite rule
// the flow lanes do not need: call-chain has no upstream nil-graph
// guard, so a nil Neo4j must never be dispatched into a mount. The
// builder returns nil, leaving the lane handler nil so flag-ON
// answers the dest local 503 instead of panicking or forwarding.
func TestCodeCallChainBuilderRefusesNilReader(t *testing.T) {
	t.Parallel()

	if got := codeCallChainHandler(coreserve.GraphBackendNeo4j, coreserve.CodeGraphDeps{}); got != nil {
		t.Errorf("nil Neo4j builder = %#v, want nil (never dispatch a nil reader)", got)
	}
	if got := codeCallChainHandler(coreserve.GraphBackendNeo4j, codeCallChainDeps(callChainEmptyGraph())); got == nil {
		t.Error("scripted-graph builder = nil, want the mounted lane")
	}
}

// TestCodeCallChainNilContentServesDegraded pins the Content-nil
// posture: with a canonical repository id the selector resolves
// without a store, the chain read still goes through the forwarded
// graph reader (recorded), and the answer matches the direct mount
// byte for byte.
func TestCodeCallChainNilContentServesDegraded(t *testing.T) {
	t.Parallel()

	graph := callChainEmptyGraph()
	_, lane, _, _ := codeCallChainServer(t, codeCallChainLaneHandler(t, graph), nil)
	before := graph.runs.Load()
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, EnvelopeMIME))
	want := codeCallChainReferenceAnswer(t, codeCallChainCanonicalBody, EnvelopeMIME)
	if rec.Code != http.StatusOK || rec.Body.String() != want.Body.String() {
		t.Fatalf("nil-content = %d %q, want the direct-mount 200 %q", rec.Code, rec.Body.String(), want.Body.String())
	}
	if got := graph.runs.Load() - before; got != 1 {
		t.Fatalf("nil-content: graph statements = %d, want the 1 attempted chain read", got)
	}
}

// TestCodeCallChainGraphErrorStaysLocal pins the graph-failure
// shape: a failing graph reader answers locally (never a forward),
// with the same bytes the direct mount writes.
func TestCodeCallChainGraphErrorStaysLocal(t *testing.T) {
	t.Parallel()

	graph := &callChainGraph{err: errors.New("call-chain probe: backend exploded")}
	_, lane, core, counter := codeCallChainServer(t, codeCallChainLaneHandler(t, graph), nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, EnvelopeMIME))

	direct := http.NewServeMux()
	if err := coreserve.MountCodeCallChain(direct, codeCallChainDeps(&callChainGraph{err: graph.err})); err != nil {
		t.Fatalf("MountCodeCallChain: %v", err)
	}
	req := codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, EnvelopeMIME)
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
	counter.AssertZero(t, "call-chain graph error")
}

// TestCodeCallChainProofRead is the P-READ proof for the call-chain
// lane: the shared-key ON success emits one Neo4j read span from the
// scripted graph path and every leg has zero core-origin calls.
func TestCodeCallChainProofRead(t *testing.T) {
	t.Parallel()

	graph := callChainEmptyGraph()
	srv, lane, _, _ := codeCallChainServer(t, codeCallChainLaneHandler(t, graph), nil)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, lane)

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "call-chain local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeCallChainPath, Credential: "valid", Body: codeCallChainCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "call-chain denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeCallChainPath, Credential: "missing", Body: codeCallChainCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeCallChainBudgetExpiryAnswersRetryable503 pins the lane's
// own budget message: a library that returns without writing after
// the request budget expired gets the retryable 503 carrying the
// call-chain fixed message, and files local_retryable_503. An
// already-expired parent context makes the budget expire
// deterministically.
func TestCodeCallChainBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeCallChainServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeCallChainLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeCallChainBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the call-chain budget message with reason timeout", body)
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

// TestCodeCallChainUnconfiguredMessageText pins the lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestCodeCallChainUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, lane, _, _ := codeCallChainServer(t, nil, nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-graph call-chain compute is not configured") {
		t.Errorf("no handler body = %q, want the call-chain unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "taint-path compute is not configured") ||
		strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeCallChainDenyBranch pins the family authorizer deny on the
// call-chain lane: the documented 403 with zero graph statements
// and zero core contact (reached only through the As seam today, as
// on the flow lanes).
func TestCodeCallChainDenyBranch(t *testing.T) {
	t.Parallel()

	graph := callChainEmptyGraph()
	srv, _, core, _ := codeCallChainServer(t, codeCallChainLaneHandler(t, graph), nil)
	rec := httptest.NewRecorder()
	srv.serveCodeCallChainLocalAs(rec, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeGraphFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if graph.runs.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: graph statements %d core hits %d, want 0 and 0", graph.runs.Load(), core.hits)
	}
}

// TestCodeCallChainOnFilesLocalOutcome pins the dispatch filing for
// the ON success: local_ok on the native lane, core_ok zero.
func TestCodeCallChainOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	graph := callChainEmptyGraph()
	tel := NewTelemetry(nil)
	_, lane, _, _ := codeCallChainServer(t, codeCallChainLaneHandler(t, graph), tel)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainPath, codeCallChainCanonicalBody, ""))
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
