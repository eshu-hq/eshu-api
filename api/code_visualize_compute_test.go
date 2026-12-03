// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-visualize flag-gated local compute (satellite
// eshu-hq/eshu-api#398, epic #69): the dark lane for POST
// /api/v0/code/visualize on the pattern the code-cypher lane
// (#376) proved and the code-flow taint-path lane (#386)
// established. The route keeps its W6d wave entry
// (api/code_cypher_wave.go); only the terminal behind the untouched
// wave gate changes, through codeCypherWaveTerminal
// (api/code_cypher_wave.go), and only for visualize — cypher keeps
// the lane #376 lands.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeCypherTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally through the shared code-cypher local core
// (api/code_cypher_local.go): the pinned coreserve visualize mount
// (MountCodeVisualize over an already-opened GraphQuery, built by
// buildCodeVisualizeHandler — lane code never opens drivers)
// answers in-process with zero core-origin HTTP calls. Byte parity
// comes from running core code: this lane owns no Cypher gate of
// its own (upstream boundedVisualizationCypher rejects a CREATE
// body exactly as the direct mount does, pinned below; the
// row-window truncation marker is upstream too, pinned by
// TestCodeVisualizeTruncationParity), no SQL, and no handler bytes.
//
// Satellite-side admission parity (the named risk): the wave gate
// (codeCypherReadGate) and the family authorizer
// (authorizeCodeCypherSharedKey) sit ahead of the switch exactly as
// on today's forward path — shared-key terminates, scoped/OIDC
// bearers and session cookies relay explicitly, credential-less
// callers get the standing 401 — and the local core re-checks the
// authorizer, injects core's shared principal, and bounds the call
// at the 30 s request budget, all before the library runs.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// codeVisualizeMutationBody carries a mutation keyword the handler
// must reject with 400 before any graph read (upstream owns the
// gate; the lane proves parity with the direct mount, never a
// reimplementation).
const codeVisualizeMutationBody = `{"cypher_query":"CREATE (n:Node) RETURN n"}`

// codeVisualizeTruncatedBody pins a small row window so the
// row-window truncation marker runs: three scripted rows against a
// limit of two.
const codeVisualizeTruncatedBody = `{"cypher_query":"MATCH (n:Function) RETURN n","limit":2}`

// codeVisualizeFakeGraph is a scripted coreserve.GraphQuery: run
// answers Run, calls counts every Run entry. It emits no spans by
// design; span evidence comes from the production QueryRunner in
// the P-READ proof.
type codeVisualizeFakeGraph struct {
	run   func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error)
	calls atomic.Int32
}

var _ coreserve.GraphQuery = (*codeVisualizeFakeGraph)(nil)

// Run answers one graph read through the scripted func.
func (f *codeVisualizeFakeGraph) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	f.calls.Add(1)
	return f.run(ctx, cypher, params)
}

// RunSingle answers one single-row read through Run, with core's
// zero-row semantics.
func (f *codeVisualizeFakeGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := f.Run(ctx, cypher, params)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// codeVisualizeSuccessRows is the canned graph read every success
// leg serves: one scalar row, no graph types needed. The packet
// projection ignores non-graph values, so the reference answer is
// the exact 200 packet the direct mount writes — asserted by byte
// parity below, never invented.
func codeVisualizeSuccessRows() []map[string]any {
	return []map[string]any{{"count": 42}}
}

// codeVisualizeBuild mounts the real coreserve visualize handler
// over graph through the seam the boot uses, and fails the test on
// build error.
func codeVisualizeBuild(t *testing.T, graph coreserve.GraphQuery) http.Handler {
	t.Helper()
	handler, err := buildCodeVisualizeHandler(graph)
	if err != nil {
		t.Fatalf("buildCodeVisualizeHandler: %v", err)
	}
	return handler
}

// codeVisualizeScriptedHandler is codeVisualizeBuild over a
// scripted fake graph, with the fake for call counts.
func codeVisualizeScriptedHandler(t *testing.T, run func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error)) (http.Handler, *codeVisualizeFakeGraph) {
	t.Helper()
	graph := &codeVisualizeFakeGraph{run: run}
	return codeVisualizeBuild(t, graph), graph
}

// codeVisualizeServer builds a server with the visualize lane ON
// over handler, a live stub core, and a counting transport. A nil
// handler leaves the lane unconfigured.
func codeVisualizeServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeVisualizeCompute(true)
	if handler != nil {
		srv.WithCodeVisualizeHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// serveCodeVisualize sends one shared-key POST through handler,
// reusing the wave's request builder (key, negotiation, and
// correlation ID exactly as the behavior suites send them).
func serveCodeVisualize(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, codeCypherAuthedPost(target, body, accept))
	return rec
}

// codeVisualizeReferenceAnswer is what the pinned coreserve
// visualize handler writes for body when mounted directly over a
// scripted fake graph, with core's shared principal injected the
// way the local lane injects it: the reference bytes the lane must
// reproduce.
func codeVisualizeReferenceAnswer(t *testing.T, body, accept string, run func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error)) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeVisualize(mux, coreserve.CodeCypherDeps{Neo4j: &codeVisualizeFakeGraph{run: run}}); err != nil {
		t.Fatalf("MountCodeVisualize: %v", err)
	}
	req := codeCypherAuthedPost(codeVisualizeComputePath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// TestCodeVisualizeComputeFlagParses pins the flag forms and that
// no sibling flag enables this lane.
func TestCodeVisualizeComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeVisualizeComputeEnvVar != "ESHU_API_CODE_VISUALIZE_COMPUTE" {
		t.Fatalf("flag name = %q", CodeVisualizeComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeVisualizeComputeEnabled(func(key string) string {
			if key == CodeVisualizeComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{
		CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar,
		CodeFlowTaintPathComputeEnvVar, CodeFlowReachingDefComputeEnvVar,
		AuthComputeEnvVar, DeltaUnionComputeEnvVar,
	} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeVisualizeComputeEnabled(only) {
			t.Errorf("%s must not enable the visualize lane", sibling)
		}
	}
	t.Setenv(CodeVisualizeComputeEnvVar, "")
	if CodeVisualizeComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeVisualizeCensus is the static half of the zero-core
// claim for the visualize ON lane.
func TestCodeVisualizeCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/visualize", Handler: "Server.serveCodeVisualizeLocal", Credential: "shared-key"},
	})
}

// TestCodeVisualizeOnServesLocally pins the ON success path: byte
// parity with the directly mounted coreserve visualize handler in
// both negotiated shapes and on the v1 alias, one graph call per
// request, and no core contact. The packet key pins that the lane
// serves the renderable packet shape, not an invented body.
func TestCodeVisualizeOnServesLocally(t *testing.T) {
	t.Parallel()

	success := func(context.Context, string, map[string]any) ([]map[string]any, error) {
		return codeVisualizeSuccessRows(), nil
	}
	handler, graph := codeVisualizeScriptedHandler(t, success)
	_, production, core, counter := codeVisualizeServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeVisualizeComputePath, ""},
		{codeVisualizeComputePath, EnvelopeMIME},
		{"/api/v1/code/visualize", ""},
	} {
		want := codeVisualizeReferenceAnswer(t, codeCypherVisualizeBodies[0], tc.accept, success)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), "visualization_packet") {
			t.Fatalf("reference answer = %d %q, want a 200 packet", want.Code, want.Body.String())
		}
		before := graph.calls.Load()
		rec := serveCodeVisualize(production, tc.target, codeCypherVisualizeBodies[0], tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := graph.calls.Load() - before; got != 1 {
			t.Errorf("%s: graph calls = %d, want 1", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "visualize ON success")
	slash := serveCodeVisualize(production, codeVisualizeComputePath+"/", codeCypherVisualizeBodies[0], "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeVisualizeOffRollbackRelaysByteForByte pins the OFF lane
// and the exact rollback: flag off relays core bytes, ON answers
// locally, off again restores the same bytes.
func TestCodeVisualizeOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	success := func(context.Context, string, map[string]any) ([]map[string]any, error) {
		return codeVisualizeSuccessRows(), nil
	}
	handler, graph := codeVisualizeScriptedHandler(t, success)
	srv, production, core, counter := codeVisualizeServer(t, handler, nil)
	srv.WithCodeVisualizeCompute(false)

	off := serveCodeVisualize(production, codeVisualizeComputePath, codeCypherVisualizeBodies[0], "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || graph.calls.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, graph calls %d; want 1, 1, 0", core.hits, counter.Calls(), graph.calls.Load())
	}

	srv.WithCodeVisualizeCompute(true)
	if on := serveCodeVisualize(production, codeVisualizeComputePath, codeCypherVisualizeBodies[0], ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Errorf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeVisualizeCompute(false)
	back := serveCodeVisualize(production, codeVisualizeComputePath, codeCypherVisualizeBodies[0], "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || graph.calls.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, graph calls %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, graph.calls.Load())
	}
}

// TestCodeVisualizeWriteRejectedParity pins the read-only gate
// parity: a CREATE body gets the same 400 refusal locally as
// through the direct mount — the gate lives upstream
// (ValidateReadOnlyCypher path), the lane reimplements nothing —
// with zero graph calls and zero core contact either way.
func TestCodeVisualizeWriteRejectedParity(t *testing.T) {
	t.Parallel()

	protest := func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
		t.Error("graph reader called for a mutation query, want rejection before the read")
		return nil, nil
	}
	handler, graph := codeVisualizeScriptedHandler(t, func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
		_, _ = protest(ctx, cypher, params)
		return nil, nil
	})
	_, production, core, counter := codeVisualizeServer(t, handler, nil)
	for _, accept := range []string{"", EnvelopeMIME} {
		want := codeVisualizeReferenceAnswer(t, codeVisualizeMutationBody, accept, protest)
		if want.Code != http.StatusBadRequest {
			t.Fatalf("Accept %q: reference answer = %d %q, want the 400 refusal", accept, want.Code, want.Body.String())
		}
		rec := serveCodeVisualize(production, codeVisualizeComputePath, codeVisualizeMutationBody, accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("Accept %q: %d %q, want core's 400 %q", accept, rec.Code, rec.Body.String(), want.Body.String())
		}
	}
	if graph.calls.Load() != 0 || core.hits != 0 {
		t.Errorf("graph calls %d core hits %d, want 0 and 0", graph.calls.Load(), core.hits)
	}
	counter.AssertZero(t, "visualize write rejection")
}

// TestCodeVisualizeTruncationParity pins the row-window truncation
// parity: three scripted rows against a limit of two get the same
// truncated packet locally as through the direct mount — the
// window cap and its limitation marker live upstream, the lane
// reimplements nothing — with one graph call and zero core contact.
func TestCodeVisualizeTruncationParity(t *testing.T) {
	t.Parallel()

	three := func(context.Context, string, map[string]any) ([]map[string]any, error) {
		return []map[string]any{{"n": 1}, {"n": 2}, {"n": 3}}, nil
	}
	handler, graph := codeVisualizeScriptedHandler(t, three)
	_, production, core, counter := codeVisualizeServer(t, handler, nil)
	want := codeVisualizeReferenceAnswer(t, codeVisualizeTruncatedBody, "", three)
	if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"truncated":true`) {
		t.Fatalf("reference answer = %d %q, want the truncated 200 packet", want.Code, want.Body.String())
	}
	rec := serveCodeVisualize(production, codeVisualizeComputePath, codeVisualizeTruncatedBody, "")
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("truncated: %d %q, want %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	if graph.calls.Load() != 1 || core.hits != 0 {
		t.Errorf("graph calls %d core hits %d, want 1 and 0", graph.calls.Load(), core.hits)
	}
	counter.AssertZero(t, "visualize truncation")
}

// TestCodeVisualizeOnUnconfiguredFailsClosed pins the unconfigured
// shapes: no handler answers the dest local 503, and a nil graph
// refuses the build (the upstream handler would dereference it),
// zero core contact either way.
func TestCodeVisualizeOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeVisualizeServer(t, nil, nil)
	rec := serveCodeVisualize(production, codeVisualizeComputePath, codeCypherVisualizeBodies[0], "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	if _, err := buildCodeVisualizeHandler(nil); err == nil {
		t.Error("buildCodeVisualizeHandler(nil) = nil error, want refusal (never open drivers in lane code, never mount a nil graph)")
	}
}

// TestCodeVisualizeProofRead is the P-READ proof for the visualize
// lane: the shared-key ON success emits one neo4j/read span from
// the production QueryRunner path (the fake sessions emit none),
// the credential-less denial stays span-silent, and every leg has
// zero core-origin calls.
func TestCodeVisualizeProofRead(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		graphread.EnvURI: "bolt://graph.invalid:7687", graphread.EnvUsername: "reader",
		graphread.EnvPassword: "pw", graphread.EnvDatabase: "neo4j",
	}
	cfg, enabled, err := graphread.LoadConfig(func(k string) string { return env[k] }, graphread.RequiredBackend)
	if err != nil || !enabled {
		t.Fatalf("graph config: %v %v", enabled, err)
	}
	runner, err := graphread.NewQueryRunner(proofSessions{}, cfg)
	if err != nil {
		t.Fatalf("runner: %v", err)
	}

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeVisualizeCompute(true).
		WithCodeVisualizeHandler(codeVisualizeBuild(t, runner))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "visualize local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeVisualizeComputePath, Credential: "valid", Body: codeCypherVisualizeBodies[0]}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "visualize denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeVisualizeComputePath, Credential: "missing", Body: codeCypherVisualizeBodies[0]}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeVisualizeBudgetExpiryAnswersRetryable503 pins the
// visualize lane's own budget message: a library that returns
// without writing after the request budget expired gets the
// retryable 503 carrying the visualize fixed message (not a sibling
// lane's), and files local_retryable_503. An already-expired parent
// context makes the budget expire deterministically.
func TestCodeVisualizeBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeVisualizeServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeCypherAuthedPost(codeVisualizeComputePath, codeCypherVisualizeBodies[0], "")
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeVisualizeLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeCypherLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeCypherLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeVisualizeBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the visualize budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_cypher"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_cypher native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeVisualizeUnconfiguredMessageText pins the visualize
// lane's own unconfigured-503 message text (not a sibling lane's).
func TestCodeVisualizeUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeVisualizeServer(t, nil, nil)
	rec := serveCodeVisualize(production, codeVisualizeComputePath, codeCypherVisualizeBodies[0], "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code-visualize compute is not configured") {
		t.Errorf("no handler body = %q, want the visualize unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeVisualizeDenyBranch pins the family authorizer deny on
// the visualize lane: the documented 403 with zero graph calls
// (reached only through the As seam today, as on the cypher and
// flow lanes).
func TestCodeVisualizeDenyBranch(t *testing.T) {
	t.Parallel()

	success := func(context.Context, string, map[string]any) ([]map[string]any, error) {
		return codeVisualizeSuccessRows(), nil
	}
	handler, graph := codeVisualizeScriptedHandler(t, success)
	srv, _, core, _ := codeVisualizeServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeVisualizeLocalAs(rec, codeCypherAuthedPost(codeVisualizeComputePath, codeCypherVisualizeBodies[0], ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeCypherFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if graph.calls.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: graph calls %d core hits %d, want 0 and 0", graph.calls.Load(), core.hits)
	}
}
