// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-graph call-chain compare dark lane (satellite
// eshu-hq/eshu-api#373): the flag, the OFF rollback, the zero-core
// census claim, the ON success over the REAL coreserve compare mount
// on a scripted single-hop graph (byte parity, never invented
// bodies), and the unconfigured fail-closed shapes. Content stays
// nil; nil Neo4j never mounts. Profile is local_authoritative
// (production 501s, pinned); gate matrix rides the wave gate.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// codeCallChainCompareCanonicalBody names a canonical repository id
// (the only selector the dark lane resolves); entity ids ride along
// so the lane skips name resolution and exercises the BFS directly.
const codeCallChainCompareCanonicalBody = `{"repo_id":"repository:r_payments","start":"a","end":"e","start_entity_id":"a","end_entity_id":"e","max_depth":4,"max_paths":5}`

// callChainCompareGraph is a scripted localquery.GraphQuery
// answering hop reads from a fixed edge map; it counts Runs and
// emits one Neo4j read span per call through the context recorder.
type callChainCompareGraph struct {
	runs atomic.Int32
	rows map[string][]map[string]any
	err  error
}

// callChainCompareSingleHop answers one single-hop path a→e.
func callChainCompareSingleHop() *callChainCompareGraph {
	edge := map[string]any{"id": "e", "name": "e", "repo_id": "repository:r_payments", "edge_confidence": 0.9}
	return &callChainCompareGraph{rows: map[string][]map[string]any{"a": {edge}}}
}

func (g *callChainCompareGraph) Run(ctx context.Context, _ string, params map[string]any) ([]map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "compare test read"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	id, _ := params["source_entity_id"].(string)
	return g.rows[id], nil
}

func (g *callChainCompareGraph) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "compare test read single"})
	g.runs.Add(1)
	if g.err != nil {
		return nil, g.err
	}
	return nil, nil
}

// codeCallChainCompareDeps wires the canonical degraded deps: the
// scripted graph, nil Content, the Neo4j backend, and the
// local_authoritative profile the compare capability requires.
func codeCallChainCompareDeps(graph *callChainCompareGraph) codequery.CodeGraphDeps {
	return codequery.CodeGraphDeps{
		GraphBackend: localquery.GraphBackendNeo4j,
		Neo4j:        graph,
		Profile:      localquery.QueryProfile("local_authoritative"),
	}
}

// codeCallChainCompareLaneHandler builds the lane handler through
// the codeCallChainCompareHandler builder over the scripted graph.
func codeCallChainCompareLaneHandler(t *testing.T, graph *callChainCompareGraph) http.Handler {
	t.Helper()
	handler := codeCallChainCompareHandler(localquery.GraphBackendNeo4j, codeCallChainCompareDeps(graph))
	if handler == nil {
		t.Fatal("codeCallChainCompareHandler over a scripted graph returned nil, want the mounted lane")
	}
	return handler
}

// codeCallChainCompareServer builds a server with the lane ON over handler,
// a live stub core, and a counting transport, returning the
// production handler behind the registered code-graph wave (gate
// plus per-entry terminal). A nil handler leaves the lane
// unconfigured.
func codeCallChainCompareServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	if handler != nil {
		srv.WithCodeCallChainCompareHandler(handler)
	}
	return srv, srv.Handler(DefaultV0Sunset), core
}

// codeCallChainCompareReferenceAnswer is what the pinned coreserve
// compare handler writes for body when mounted directly (shared
// principal injected like the lane). It returns the scripted graph
// so tests pin statement counts against the reference's.
func codeCallChainCompareReferenceAnswer(t *testing.T, body, accept string) (*httptest.ResponseRecorder, *callChainCompareGraph) {
	t.Helper()
	graph := callChainCompareSingleHop()
	mux := http.NewServeMux()
	if err := codequery.MountCodeCallChainCompare(mux, codeCallChainCompareDeps(graph)); err != nil {
		t.Fatalf("MountCodeCallChainCompare: %v", err)
	}
	req := codeFlowCfgRequest(codeCallChainComparePath, body, accept)
	req = req.WithContext(localquery.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec, graph
}

// TestCodeCallChainComparePathSingleSpelling pins the two spellings
// of the compare route path together: the production constant the
// terminal switch matches (api/code_graph_wave_terminal.go) and the
// test-suite constant the behavior suites share
// (api/code_graph_conformance_test.go). The wave table stays the
// frozen source; the production constant follows the sibling-lane
// convention (codeFlowCfgSummaryPath and kin own their spellings
// the same way), so the pin — not a second rename — keeps the two
// from silently diverging.
func TestCodeCallChainComparePathSingleSpelling(t *testing.T) {
	t.Parallel()

	if codeCallChainComparePath != codeGraphComparePath {
		t.Fatalf("compare path spellings diverged: production %q vs test %q",
			codeCallChainComparePath, codeGraphComparePath)
	}
}

// TestCodeCallChainCompareCensus is the static half of the zero-core
// claim for the compare ON lane.
func TestCodeCallChainCompareCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/call-chain/compare", Handler: "Server.serveCodeCallChainCompareLocal", Credential: "shared-key"},
	})
}

// TestCodeCallChainCompareOnServesLocally pins the ON success path:
// byte parity with the direct mount in both negotiated shapes, one
// graph statement per call, zero core contact.
func TestCodeCallChainCompareOnServesLocally(t *testing.T) {
	t.Parallel()

	graph := callChainCompareSingleHop()
	_, lane, core := codeCallChainCompareServer(t, codeCallChainCompareLaneHandler(t, graph), nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeCallChainComparePath, ""},
		{codeCallChainComparePath, EnvelopeMIME},
	} {
		want, _ := codeCallChainCompareReferenceAnswer(t, codeCallChainCompareCanonicalBody, tc.accept)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"paths"`) {
			t.Fatalf("reference answer = %d %q, want a 200 paths page", want.Code, want.Body.String())
		}
		before := graph.runs.Load()
		rec := httptest.NewRecorder()
		lane.ServeHTTP(rec, codeFlowCfgRequest(tc.target, codeCallChainCompareCanonicalBody, tc.accept))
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

	slash := httptest.NewRecorder()
	lane.ServeHTTP(slash, codeFlowCfgRequest(codeCallChainComparePath+"/", codeCallChainCompareCanonicalBody, ""))
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeCallChainCompareOnUnconfiguredFailsClosed pins the
// unconfigured shape: no handler answers the dest permanent 503
// with zero core contact (nil readers never reach a mount — the
// builder refuses them — so there is no nil-reader leg).
func TestCodeCallChainCompareOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, lane, core := codeCallChainCompareServer(t, nil, nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainComparePath, codeCallChainCompareCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}
}

// TestCodeCallChainCompareBuilderRefusesNilReader pins the satellite
// rule: nil Neo4j never reaches a mount — the builder returns nil
// so flag-ON answers the dest local 503.
func TestCodeCallChainCompareBuilderRefusesNilReader(t *testing.T) {
	t.Parallel()

	if got := codeCallChainCompareHandler(localquery.GraphBackendNeo4j, codequery.CodeGraphDeps{}); got != nil {
		t.Errorf("nil Neo4j builder = %#v, want nil (never dispatch a nil reader)", got)
	}
	if got := codeCallChainCompareHandler(localquery.GraphBackendNeo4j, codeCallChainCompareDeps(callChainCompareSingleHop())); got == nil {
		t.Error("scripted-graph builder = nil, want the mounted lane")
	}
}

// TestCodeCallChainCompareNilContentServesDegraded pins the
// Content-nil posture: canonical ids resolve without a store and
// the answer matches the direct mount byte for byte.
func TestCodeCallChainCompareNilContentServesDegraded(t *testing.T) {
	t.Parallel()

	graph := callChainCompareSingleHop()
	_, lane, _ := codeCallChainCompareServer(t, codeCallChainCompareLaneHandler(t, graph), nil)
	before := graph.runs.Load()
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainComparePath, codeCallChainCompareCanonicalBody, EnvelopeMIME))
	want, _ := codeCallChainCompareReferenceAnswer(t, codeCallChainCompareCanonicalBody, EnvelopeMIME)
	if rec.Code != http.StatusOK || rec.Body.String() != want.Body.String() {
		t.Fatalf("nil-content = %d %q, want the direct-mount 200 %q", rec.Code, rec.Body.String(), want.Body.String())
	}
	if got := graph.runs.Load() - before; got != 1 {
		t.Fatalf("nil-content: graph statements = %d, want the 1 attempted compare read", got)
	}
}

// TestCodeCallChainCompareGraphErrorStaysLocal pins the graph-failure
// shape: a failing reader answers locally with the direct mount's
// bytes (never a forward).
func TestCodeCallChainCompareGraphErrorStaysLocal(t *testing.T) {
	t.Parallel()

	graph := &callChainCompareGraph{err: errors.New("compare probe: backend exploded")}
	_, lane, core := codeCallChainCompareServer(t, codeCallChainCompareLaneHandler(t, graph), nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainComparePath, codeCallChainCompareCanonicalBody, EnvelopeMIME))

	direct := http.NewServeMux()
	errGraph := &callChainCompareGraph{err: graph.err}
	if err := codequery.MountCodeCallChainCompare(direct, codeCallChainCompareDeps(errGraph)); err != nil {
		t.Fatalf("MountCodeCallChainCompare: %v", err)
	}
	req := codeFlowCfgRequest(codeCallChainComparePath, codeCallChainCompareCanonicalBody, EnvelopeMIME)
	req = req.WithContext(localquery.ContextWithSharedAuthContext(req.Context()))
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
}

// TestCodeCallChainCompareOnCoreOrder pins the non-canonical 400
// and name-selector 404 against the direct mount's bytes; lane
// statement counts match the reference's, with zero core calls.
func TestCodeCallChainCompareOnCoreOrder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
	}{
		{"non-canonical selector", `{"repo_id":"my-repo","start_entity_id":"a","end_entity_id":"e","max_depth":4,"max_paths":5}`},
		{"name selector", `{"start":"wrapper","end":"helper","repo_id":"repository:r_payments","max_depth":4,"max_paths":5}`},
	} {
		graph := callChainCompareSingleHop()
		_, lane, core := codeCallChainCompareServer(t, codeCallChainCompareLaneHandler(t, graph), nil)
		laneBefore := graph.runs.Load()
		rec := httptest.NewRecorder()
		lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainComparePath, tc.body, ""))
		laneDelta := graph.runs.Load() - laneBefore
		want, refGraph := codeCallChainCompareReferenceAnswer(t, tc.body, "")
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s: %d %q, want core's answer %d %q", tc.name, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if laneDelta != refGraph.runs.Load() {
			t.Errorf("%s: lane statements %d, reference statements %d, want parity", tc.name, laneDelta, refGraph.runs.Load())
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits %d, want 0", tc.name, core.hits)
		}
	}
}

// TestCodeCallChainCompareBudgetExpiryAnswersRetryable503 pins the
// retryable 503 with the lane's own budget message (expired parent
// context makes the budget expire deterministically).
func TestCodeCallChainCompareBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core := codeCallChainCompareServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeFlowCfgRequest(codeCallChainComparePath, codeCallChainCompareCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeCallChainCompareLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeCallChainCompareBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the compare budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_graph"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_graph native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeCallChainCompareUnconfiguredMessageText pins the lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestCodeCallChainCompareUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, lane, _ := codeCallChainCompareServer(t, nil, nil)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainComparePath, codeCallChainCompareCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-graph call-chain compare compute is not configured") {
		t.Errorf("no handler body = %q, want the compare unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "call-chain compute is not configured") &&
		!strings.Contains(rec.Body.String(), "call-chain compare compute is not configured") {
		t.Errorf("no handler body carries the call-chain lane message: %q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "taint-path compute is not configured") ||
		strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeCallChainCompareDenyBranch pins the family deny: the 403
// with zero graph statements and zero core contact (As seam only).
func TestCodeCallChainCompareDenyBranch(t *testing.T) {
	t.Parallel()

	graph := callChainCompareSingleHop()
	srv, _, core := codeCallChainCompareServer(t, codeCallChainCompareLaneHandler(t, graph), nil)
	rec := httptest.NewRecorder()
	srv.serveCodeCallChainCompareLocalAs(rec, codeFlowCfgRequest(codeCallChainComparePath, codeCallChainCompareCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeGraphFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if graph.runs.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: graph statements %d core hits %d, want 0 and 0", graph.runs.Load(), core.hits)
	}
}

// TestCodeCallChainCompareOnFilesLocalOutcome pins the ON filing:
// local_ok on the native lane, core_ok zero.
func TestCodeCallChainCompareOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	graph := callChainCompareSingleHop()
	tel := NewTelemetry(nil)
	_, lane, _ := codeCallChainCompareServer(t, codeCallChainCompareLaneHandler(t, graph), tel)
	rec := httptest.NewRecorder()
	lane.ServeHTTP(rec, codeFlowCfgRequest(codeCallChainComparePath, codeCallChainCompareCanonicalBody, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("ON = %d %q, want 200", rec.Code, rec.Body.String())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_graph"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_graph native local_ok = %d, want 1", got)
	}
	if got := snap.dispatches["code_graph"][viaNative]["core_ok"]; got != 0 {
		t.Errorf("code_graph native core_ok = %d, want 0", got)
	}
}
