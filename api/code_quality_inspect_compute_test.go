// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code quality-inspect flag-gated lane matrix (satellite
// eshu-hq/eshu-api#389, epic #69): the flag, the OFF rollback, the
// zero-core census, the ON success path over the REAL coreserve
// quality-inspect mount (v0.8.0 MountCodeQualityInspect over a
// scripted graph fake), and the unconfigured fail-closed shapes.
// The canonical "repo-1" selector short-circuits before any store,
// so the inspect read is exactly one bounded Neo4j run; the fake
// records the same (neo4j, read) span the production graphread
// runner records per bounded read, which the P-READ proof asserts.
// Byte parity comes from running core code: this lane owns no SQL
// and no handler bytes. Named divergences mirror the complexity
// lane: only canonical repository ids resolve (Content is nil in
// the lane deps, so a name/slug selector answers core's 400 where
// prod resolves it); the slash twin gets the library mux's 404;
// the 30 s budget answers the retryable 503 when the library
// returns without writing after expiry.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// qualityInspectGraphFake is the test stand-in for the production
// graphread adapter plus Neo4j: it answers the inspect scan with
// three ranked rows and counts bounded reads. Each Run or RunSingle
// records one (neo4j, read) span through the request context, the
// same span the production graphread runner records per bounded
// read, so the P-READ proof asserts a span the lane actually
// issued. Selector lookups (cypher carrying the repo_selector
// param) miss with zero rows, so a name/slug selector takes the
// miss shape (Run plus RunSingle) and answers core's 400. Content
// stays nil on the canonical path: the "repo-1" selector is
// canonical and short-circuits before any store, and the inspect
// branch performs no content enrichment.
type qualityInspectGraphFake struct {
	calls atomic.Int32
	rows  func() []map[string]any
	err   error
}

func (f *qualityInspectGraphFake) Run(ctx context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	f.calls.Add(1)
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "quality-inspect test read"})
	if f.err != nil {
		return nil, f.err
	}
	if strings.Contains(cypher, "repo_selector") {
		return nil, nil
	}
	return f.rows(), nil
}

func (f *qualityInspectGraphFake) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	f.calls.Add(1)
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "quality-inspect test single"})
	if f.err != nil {
		return nil, f.err
	}
	return nil, nil
}

// qualityInspectRows is the ranked page the fake serves: three rows
// so a limit-2 request truncates, in the same field shapes the
// upstream seam tests serve.
func qualityInspectRows() []map[string]any {
	return []map[string]any{
		{
			"entity_id": "function:checkout", "name": "checkout",
			"labels": []any{"Function"}, "file_path": "src/payments.ts",
			"repo_id": "repo-1", "repo_name": "payments-service",
			"language": "typescript", "start_line": int64(10), "end_line": int64(42),
			"line_count": int64(33), "argument_count": int64(2), "complexity": int64(8),
		},
		{
			"entity_id": "function:refund", "name": "refund",
			"labels": []any{"Function"}, "file_path": "src/refunds.ts",
			"repo_id": "repo-1", "repo_name": "payments-service",
			"language": "typescript", "start_line": int64(5), "end_line": int64(28),
			"line_count": int64(24), "argument_count": int64(1), "complexity": int64(5),
		},
		{
			"entity_id": "function:overflow", "name": "overflow",
			"labels": []any{"Function"}, "file_path": "src/overflow.ts",
			"repo_id": "repo-1", "repo_name": "payments-service",
			"language": "typescript", "start_line": int64(1), "end_line": int64(22),
			"line_count": int64(22), "argument_count": int64(1), "complexity": int64(4),
		},
	}
}

// qualityInspectCanonicalBody is the valid inspect request: a
// canonical repository id plus a limit that truncates the
// three-row page.
const qualityInspectCanonicalBody = `{"check":"function_length","repo_id":"repo-1","min_lines":20,"limit":2}`

// qualityInspectHandler mounts the real coreserve quality-inspect
// handler over graph through core's mount seam: the handler family
// the boot attaches. A nil graph is the unconfigured reader:
// upstream MountCodeQualityInspect carries no nil-Neo4j guard and
// would dispatch on a nil reader, so the builder refuses and
// returns nil instead — never call any Mount on a nil graph. The
// flag-ON lane then answers the dest local 503 through the
// handler-nil branch, never a forward and never a panic. Content
// is nil in this lane (the selector short-circuits on the
// canonical id and the inspect branch performs no enrichment); a
// nil mux is a mount error like upstream.
func qualityInspectHandler(t *testing.T, graph *qualityInspectGraphFake) http.Handler {
	t.Helper()
	if graph == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeQualityInspect(mux, coreserve.CodeGraphScanDeps{Neo4j: graph}); err != nil {
		t.Fatalf("MountCodeQualityInspect: %v", err)
	}
	return mux
}

// qualityInspectLaneServer builds a server with the lane ON over
// handler, a live stub core, and a counting transport. A nil
// handler leaves the lane unconfigured.
func qualityInspectLaneServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeQualityInspectCompute(true)
	if handler != nil {
		srv.WithCodeQualityInspectHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, core, counter
}

// qualityInspectLaneChain wires the lane exactly as the future
// registerCodeScanWave terminal swap will: the untouched wave gate
// in front of the flag switch, on the native lane, with the slash
// twin registered beside the exact path. Proof and parity tests
// drive this chain; the production registration change itself is
// boot/wiring scope.
func qualityInspectLaneChain(srv *Server, rec *RecordingStoreSpans) http.Handler {
	gated := srv.instrumented(viaNative, srv.codeScanReadGate(http.HandlerFunc(srv.serveCodeQualityInspectRouted)))
	mux := http.NewServeMux()
	mux.Handle("POST /api/v0/code/quality/inspect", gated)
	mux.Handle("POST /api/v0/code/quality/inspect/", gated)
	chain := v1PrefixAliasMiddleware(mux)
	if rec == nil {
		return chain
	}
	return withStoreSpanRecorder(rec, chain)
}

// qualityInspectRequest builds one shared-key quality-inspect POST.
func qualityInspectRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveQualityInspect sends one shared-key quality-inspect POST
// through handler.
func serveQualityInspect(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, qualityInspectRequest(target, body, accept))
	return rec
}

// qualityInspectReferenceAnswer is what the pinned coreserve
// quality-inspect handler writes for body when mounted directly,
// with core's shared principal injected the way the local lane
// injects it.
func qualityInspectReferenceAnswer(t *testing.T, body, accept string, graphErr error) *httptest.ResponseRecorder {
	t.Helper()
	fake := &qualityInspectGraphFake{rows: qualityInspectRows, err: graphErr}
	handler := qualityInspectHandler(t, fake)
	req := qualityInspectRequest(codeQualityInspectPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeQualityInspectComputeFlagParses pins the flag literal and
// forms, and that no sibling compute flag enables this lane.
func TestCodeQualityInspectComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeQualityInspectComputeEnvVar != "ESHU_API_CODE_SCAN_QUALITY_INSPECT_COMPUTE" {
		t.Fatalf("flag name = %q", CodeQualityInspectComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeQualityInspectComputeEnabled(func(key string) string {
			if key == CodeQualityInspectComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowTaintPathComputeEnvVar, CodeFlowCfgSummaryComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeQualityInspectComputeEnabled(only) {
			t.Errorf("%s must not enable the quality-inspect lane", sibling)
		}
	}
	t.Setenv(CodeQualityInspectComputeEnvVar, "")
	if CodeQualityInspectComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeQualityInspectCensus is the static half of the zero-core
// claim for the quality-inspect ON lane.
func TestCodeQualityInspectCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/quality/inspect", Handler: "Server.serveCodeQualityInspectLocal", Credential: "shared-key"},
	})
}

// TestCodeQualityInspectOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve quality-inspect
// handler in both negotiated shapes plus the v1 alias, one bounded
// graph read per call, and no core contact.
func TestCodeQualityInspectOnServesLocally(t *testing.T) {
	t.Parallel()

	graph := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := qualityInspectHandler(t, graph)
	srv, core, counter := qualityInspectLaneServer(t, handler, nil)
	chain := qualityInspectLaneChain(srv, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeQualityInspectPath, ""},
		{codeQualityInspectPath, EnvelopeMIME},
		{"/api/v1/code/quality/inspect", ""},
	} {
		want := qualityInspectReferenceAnswer(t, qualityInspectCanonicalBody, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"truncated":true`) {
			t.Fatalf("reference answer = %d %q, want a 200 truncated page", want.Code, want.Body.String())
		}
		before := graph.calls.Load()
		rec := serveQualityInspect(chain, tc.target, qualityInspectCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got, wantType := rec.Header().Get("Content-Type"), want.Header().Get("Content-Type"); got != wantType {
			t.Errorf("%s: Content-Type = %q, want %q", tc.target, got, wantType)
		}
		if got := graph.calls.Load() - before; got != 1 {
			t.Errorf("%s: bounded reads = %d, want 1", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "quality-inspect ON success")
	if CodeQualityInspectRequestBudget != dispatchTimeout {
		t.Errorf("budget %v, want the relay dispatch timeout %v", CodeQualityInspectRequestBudget, dispatchTimeout)
	}

	slash := serveQualityInspect(chain, codeQualityInspectPath+"/", qualityInspectCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeQualityInspectOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeQualityInspectOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	graph := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := qualityInspectHandler(t, graph)
	srv, core, counter := qualityInspectLaneServer(t, handler, nil)
	srv.WithCodeQualityInspectCompute(false)
	chain := qualityInspectLaneChain(srv, nil)

	off := serveQualityInspect(chain, codeQualityInspectPath, qualityInspectCanonicalBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || graph.calls.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, bounded reads %d; want 1, 1, 0", core.hits, counter.Calls(), graph.calls.Load())
	}

	srv.WithCodeQualityInspectCompute(true)
	if on := serveQualityInspect(chain, codeQualityInspectPath, qualityInspectCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Errorf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeQualityInspectCompute(false)
	back := serveQualityInspect(chain, codeQualityInspectPath, qualityInspectCanonicalBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || graph.calls.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, bounded reads %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, graph.calls.Load())
	}
}

// TestCodeQualityInspectOnUnconfiguredFailsClosed pins the two
// unconfigured shapes: no handler attached (the dest local 503 with
// the lane's own message) and no core origin (the standing local
// 503), both with zero bounded reads and zero core contact.
func TestCodeQualityInspectOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	srv, core, _ := qualityInspectLaneServer(t, nil, nil)
	chain := qualityInspectLaneChain(srv, nil)
	rec := serveQualityInspect(chain, codeQualityInspectPath, qualityInspectCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code quality-inspect compute is not configured") {
		t.Errorf("no handler body = %q, want the quality-inspect unconfigured message", rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	graph := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := qualityInspectHandler(t, graph)
	bare := NewServer("", skeletonTestKey).WithCodeQualityInspectCompute(true).WithCodeQualityInspectHandler(handler)
	bareChain := qualityInspectLaneChain(bare, nil)
	rec = serveQualityInspect(bareChain, codeQualityInspectPath, qualityInspectCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no origin = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if graph.calls.Load() != 0 {
		t.Errorf("no origin: bounded reads = %d, want 0", graph.calls.Load())
	}
}

// TestCodeQualityInspectNilReaderRefusesLocal503 pins the
// nil-Neo4j rule: upstream MountCodeQualityInspect carries no nil
// guard, so the lane builder refuses to mount and leaves the
// handler nil — flag-ON answers the dest local 503, never a
// forward and never a mount over a nil reader.
func TestCodeQualityInspectNilReaderRefusesLocal503(t *testing.T) {
	t.Parallel()

	if got := buildCodeQualityInspectHandler(coreserve.CodeGraphScanDeps{Neo4j: nil}); got != nil {
		t.Fatalf("nil graph builder = %#v, want nil (refuse, never mount)", got)
	}
	srv, core, _ := qualityInspectLaneServer(t, nil, nil)
	chain := qualityInspectLaneChain(srv, nil)
	rec := serveQualityInspect(chain, codeQualityInspectPath, qualityInspectCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core.hits)
	}
}

// TestCodeQualityInspectOnCoreOrder pins core's answer order on the
// ON lane against the directly mounted handler's bytes: bad JSON
// 400, the unsupported-check 400, the name-selector miss 400 (two
// selector reads, never the inspect read), and the store failure
// in core's bytes with no backend leak.
func TestCodeQualityInspectOnCoreOrder(t *testing.T) {
	t.Parallel()

	boom := errors.New("permission denied hunter2")
	for _, tc := range []struct {
		name     string
		body     string
		graphErr error
		wantRuns int32
	}{
		{"bad JSON", `{"check":`, nil, 0},
		{"unsupported check", `{"check":"nope","repo_id":"repo-1"}`, nil, 0},
		{"name selector miss", `{"check":"function_length","repo_id":"my-repo"}`, nil, 2},
		{"store failure", qualityInspectCanonicalBody, boom, 1},
	} {
		for _, accept := range []string{"", EnvelopeMIME} {
			fake := &qualityInspectGraphFake{rows: qualityInspectRows, err: tc.graphErr}
			srv, core, counter := qualityInspectLaneServer(t, qualityInspectHandler(t, fake), nil)
			chain := qualityInspectLaneChain(srv, nil)
			want := qualityInspectReferenceAnswer(t, tc.body, accept, tc.graphErr)
			if tc.graphErr == nil && want.Code != http.StatusBadRequest {
				t.Fatalf("%s: reference = %d %q, want core's 400", tc.name, want.Code, want.Body.String())
			}
			rec := serveQualityInspect(chain, codeQualityInspectPath, tc.body, accept)
			if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
				t.Errorf("%s Accept %q: %d %q, want %d %q", tc.name, accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
			}
			if strings.Contains(rec.Body.String(), "hunter2") {
				t.Errorf("%s: backend text leaked: %q", tc.name, rec.Body.String())
			}
			if got := fake.calls.Load(); got != tc.wantRuns {
				t.Errorf("%s Accept %q: bounded reads = %d, want %d", tc.name, accept, got, tc.wantRuns)
			}
			if core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
			}
			counter.AssertZero(t, tc.name)
		}
	}
}

// TestCodeQualityInspectDenyBranch pins the scan-family authorizer
// deny on the lane: the documented 403 with zero bounded reads
// (reached only through the As seam today, as on the flow lanes).
func TestCodeQualityInspectDenyBranch(t *testing.T) {
	t.Parallel()

	graph := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := qualityInspectHandler(t, graph)
	srv, core, _ := qualityInspectLaneServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeQualityInspectLocalAs(rec, qualityInspectRequest(codeQualityInspectPath, qualityInspectCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeScanFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if graph.calls.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: bounded reads %d core hits %d, want 0 and 0", graph.calls.Load(), core.hits)
	}
}

// TestCodeQualityInspectOnGateMatrix pins the untouched wave gate
// on the ON lane: foreign credential classes relay to core,
// credential-less and junk-cookie callers get the dest 401, and
// neither reaches the store.
func TestCodeQualityInspectOnGateMatrix(t *testing.T) {
	t.Parallel()

	graph := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := qualityInspectHandler(t, graph)
	srv, core, _ := qualityInspectLaneServer(t, handler, nil)
	chain := qualityInspectLaneChain(srv, nil)
	for _, header := range []map[string]string{
		{"Authorization": "Bearer [REDACTED]"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodPost, codeQualityInspectPath, strings.NewReader(qualityInspectCanonicalBody))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		chain.ServeHTTP(rec, req)
		if core.hits != before+1 || rec.Body.String() != core.body {
			t.Errorf("%v: core hits +%d body %q, want an explicit relay", header, core.hits-before, rec.Body.String())
		}
	}
	for _, cookie := range []string{"", "theme=dark"} {
		req := httptest.NewRequest(http.MethodPost, codeQualityInspectPath, strings.NewReader(qualityInspectCanonicalBody))
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		chain.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("cookie %q: %d with core hits +%d, want the dest 401", cookie, rec.Code, core.hits-before)
		}
	}
	if graph.calls.Load() != 0 {
		t.Errorf("bounded reads = %d, want 0 (no shared-key call)", graph.calls.Load())
	}
}
