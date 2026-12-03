// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code bundles flag-gated lane matrix (satellite
// eshu-hq/eshu-api#371, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve bundles mount on a scripted graph, core's answer order,
// the gate matrix, and the telemetry filing. The P-READ span proof
// is TestCodeBundlesProofRead below. Shape mirrors the code-flow
// taint-path lane (api/code_flow_taint_path_compute_test.go).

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

// codeBundlesFakeGraph is a scripted coreserve.GraphQuery: the anchor
// read answers one package row, the version-count read answers its
// count, and every Run records a neo4j/read span the way the
// production graphread adapter does (internal/graphread), so the
// P-READ proof counts production-shaped spans. err, when set, fails
// every Run.
type codeBundlesFakeGraph struct {
	runs atomic.Int32
	err  error
}

func (f *codeBundlesFakeGraph) Run(ctx context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	f.runs.Add(1)
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "bundles test read"})
	if f.err != nil {
		return nil, f.err
	}
	if strings.Contains(cypher, "PackageVersion") {
		return []map[string]any{{"package_id": "pkg-1", "version_count": 2}}, nil
	}
	return []map[string]any{{"package_id": "pkg-1", "name": "wire", "ecosystem": "go"}}, nil
}

func (f *codeBundlesFakeGraph) RunSingle(context.Context, string, map[string]any) (map[string]any, error) {
	return map[string]any{}, nil
}

// codeBundlesDeps builds the lane deps over a fresh fake graph.
// Content stays nil: bundles never runs the repository selector,
// so Content is inert on this route.
func codeBundlesDeps(graphErr error) (coreserve.CodeGraphScanDeps, *codeBundlesFakeGraph) {
	fake := &codeBundlesFakeGraph{err: graphErr}
	return coreserve.CodeGraphScanDeps{Neo4j: fake}, fake
}

// codeBundlesDirectHandler mounts the pinned coreserve bundles
// handler directly: the reference bytes the lane must reproduce.
func codeBundlesDirectHandler(t *testing.T, deps coreserve.CodeGraphScanDeps) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeBundles(mux, deps); err != nil {
		t.Fatalf("MountCodeBundles: %v", err)
	}
	return mux
}

// codeBundlesReferenceAnswer is what the directly mounted coreserve
// bundles handler writes for body, with core's shared principal
// injected the way the local lane injects it.
func codeBundlesReferenceAnswer(t *testing.T, body, accept string, graphErr error) *httptest.ResponseRecorder {
	t.Helper()
	deps, _ := codeBundlesDeps(graphErr)
	req := codeFlowCfgRequest(codeBundlesPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	codeBundlesDirectHandler(t, deps).ServeHTTP(rec, req)
	return rec
}

// codeBundlesServer builds a server with the lane ON over a
// gate-wrapped routed terminal, a live stub core, and a counting
// transport. A nil handler leaves the lane unconfigured.
func codeBundlesServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeBundlesCompute(true)
	if handler != nil {
		srv.WithCodeBundlesHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	production := srv.codeScanReadGate(http.HandlerFunc(srv.serveCodeBundlesRouted))
	return srv, production, core, counter
}

// TestCodeBundlesComputeFlagParses pins the flag literal and forms:
// ""/0/false/yes off, "1"/"true" trimmed case-insensitive on, and no
// sibling lane flag enables this lane.
func TestCodeBundlesComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeBundlesComputeEnvVar != "ESHU_API_CODE_SCAN_BUNDLES_COMPUTE" {
		t.Fatalf("flag name = %q", CodeBundlesComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeBundlesComputeEnabled(func(key string) string {
			if key == CodeBundlesComputeEnvVar {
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
		if CodeBundlesComputeEnabled(only) {
			t.Errorf("%s must not enable the bundles lane", sibling)
		}
	}
	t.Setenv(CodeBundlesComputeEnvVar, "")
	if CodeBundlesComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeBundlesCensus is the static half of the zero-core claim
// for the bundles ON lane.
func TestCodeBundlesCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/bundles", Handler: "Server.serveCodeBundlesLocal", Credential: "shared-key"},
	})
}

// TestCodeBundlesOnServesLocally pins the ON success path: byte
// parity with the directly mounted coreserve bundles handler in both
// negotiated shapes, both request shapes, the anchor plus the
// version-count leg per call, the slash-twin library 404, and no
// core contact.
func TestCodeBundlesOnServesLocally(t *testing.T) {
	t.Parallel()

	deps, fake := codeBundlesDeps(nil)
	_, production, core, counter := codeBundlesServer(t, buildCodeBundlesHandler(deps), nil)
	for _, tc := range []struct {
		body, accept string
	}{
		{`{"query":"wire"}`, ""},
		{`{"query":"wire"}`, EnvelopeMIME},
		{`{"ecosystem":"go"}`, ""},
		{`{"ecosystem":"go"}`, EnvelopeMIME},
	} {
		want := codeBundlesReferenceAnswer(t, tc.body, tc.accept, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"bundles"`) {
			t.Fatalf("reference answer = %d %q, want a 200 bundles page", want.Code, want.Body.String())
		}
		if !strings.Contains(want.Body.String(), `"version_count":2`) {
			t.Fatalf("reference answer = %d %q, want the version-count leg zero-filled", want.Code, want.Body.String())
		}
		before := fake.runs.Load()
		rec := serveCodeFlowCfg(production, codeBundlesPath, tc.body, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("body %s Accept %q: %d %q\nwant %d %q", tc.body, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := fake.runs.Load() - before; got != 2 {
			t.Errorf("body %s Accept %q: graph runs = %d, want 2 (anchor plus version counts)", tc.body, tc.accept, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "bundles ON success")
	if CodeBundlesRequestBudget != dispatchTimeout {
		t.Errorf("budget %v, want the relay dispatch timeout %v", CodeBundlesRequestBudget, dispatchTimeout)
	}

	slash := serveCodeFlowCfg(production, codeBundlesPath+"/", `{"query":"wire"}`, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeBundlesOffRollbackRelaysByteForByte pins the OFF lane and
// the exact rollback: flag off relays core bytes, ON answers
// locally, off again restores the same bytes.
func TestCodeBundlesOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	deps, fake := codeBundlesDeps(nil)
	srv, production, core, counter := codeBundlesServer(t, buildCodeBundlesHandler(deps), nil)
	srv.WithCodeBundlesCompute(false)

	off := serveCodeFlowCfg(production, codeBundlesPath, `{"query":"wire"}`, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || fake.runs.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, graph runs %d; want 1, 1, 0", core.hits, counter.Calls(), fake.runs.Load())
	}

	srv.WithCodeBundlesCompute(true)
	if on := serveCodeFlowCfg(production, codeBundlesPath, `{"query":"wire"}`, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeBundlesCompute(false)
	back := serveCodeFlowCfg(production, codeBundlesPath, `{"query":"wire"}`, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || fake.runs.Load() != 2 {
		t.Errorf("rollback = %d %q (core hits %d, graph runs %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, fake.runs.Load())
	}
}

// TestCodeBundlesOnUnconfiguredFailsClosed pins the unconfigured
// shapes: no handler (dest local 503), no origin (standing local
// 503), and — the bundles-critical posture — a nil graph reader
// never reaches the mount: the builder returns nil, so flag-ON
// answers the dest local 503 instead of panicking core-side. A nil
// Content still mounts: Content is inert on this route.
func TestCodeBundlesOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeBundlesServer(t, nil, nil)
	rec := serveCodeFlowCfg(production, codeBundlesPath, `{"query":"wire"}`, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code bundles compute is not configured") {
		t.Errorf("no handler body = %q, want the bundles unconfigured message", rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	if h := buildCodeBundlesHandler(coreserve.CodeGraphScanDeps{Neo4j: nil}); h != nil {
		t.Error("nil graph reader: builder must return nil so the lane fails closed")
	}

	deps, fake := codeBundlesDeps(nil)
	srv := NewServer("", skeletonTestKey).WithCodeBundlesCompute(true).WithCodeBundlesHandler(buildCodeBundlesHandler(deps))
	gated := srv.codeScanReadGate(http.HandlerFunc(srv.serveCodeBundlesRouted))
	rec = serveCodeFlowCfg(gated, codeBundlesPath, `{"query":"wire"}`, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no origin = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if fake.runs.Load() != 0 {
		t.Errorf("no origin: graph runs = %d, want 0", fake.runs.Load())
	}

	// Nil Content degrades nothing on this route: the selector the
	// other scan legs need never runs here.
	contentNil := coreserve.CodeGraphScanDeps{Neo4j: &codeBundlesFakeGraph{}}
	if h := buildCodeBundlesHandler(contentNil); h == nil {
		t.Fatal("nil Content: builder must still mount (Content is inert for bundles)")
	} else {
		req := codeFlowCfgRequest(codeBundlesPath, `{"query":"wire"}`, "")
		req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
		got := httptest.NewRecorder()
		h.ServeHTTP(got, req)
		if got.Code != http.StatusOK {
			t.Errorf("nil Content = %d %q, want the 200 bundles page", got.Code, got.Body.String())
		}
	}
}

// TestCodeBundlesOnCoreOrder pins core's answer order on the ON
// lane against the directly mounted handler's bytes: bad JSON 400,
// the empty-selector 400 with zero graph contact, and the store
// failure in core's bytes with no backend leak.
func TestCodeBundlesOnCoreOrder(t *testing.T) {
	t.Parallel()

	boom := errors.New("permission denied hunter2")
	for _, tc := range []struct {
		name     string
		body     string
		graphErr error
		wantRuns int32
	}{
		{"bad JSON", `{"query":`, nil, 0},
		{"empty selector", `{}`, nil, 0},
		{"store failure", `{"query":"wire"}`, boom, 1},
	} {
		for _, accept := range []string{"", EnvelopeMIME} {
			deps, fake := codeBundlesDeps(tc.graphErr)
			_, production, core, counter := codeBundlesServer(t, buildCodeBundlesHandler(deps), nil)
			want := codeBundlesReferenceAnswer(t, tc.body, accept, tc.graphErr)
			if want.Code != http.StatusBadRequest && tc.graphErr == nil {
				t.Fatalf("%s: reference = %d %q, want core's 400", tc.name, want.Code, want.Body.String())
			}
			rec := serveCodeFlowCfg(production, codeBundlesPath, tc.body, accept)
			if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
				t.Errorf("%s Accept %q: %d %q, want %d %q", tc.name, accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
			}
			if strings.Contains(rec.Body.String(), "hunter2") {
				t.Errorf("%s: backend text leaked: %q", tc.name, rec.Body.String())
			}
			if got := fake.runs.Load(); got != tc.wantRuns {
				t.Errorf("%s Accept %q: graph runs = %d, want %d", tc.name, accept, got, tc.wantRuns)
			}
			if core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
			}
			counter.AssertZero(t, tc.name)
		}
	}
}

// TestCodeBundlesDenyBranch pins the scan-family authorizer deny on
// the lane: the documented 403 with zero graph runs (reached only
// through the As seam today, as on the flow lanes).
func TestCodeBundlesDenyBranch(t *testing.T) {
	t.Parallel()

	deps, fake := codeBundlesDeps(nil)
	srv, _, core, _ := codeBundlesServer(t, buildCodeBundlesHandler(deps), nil)
	rec := httptest.NewRecorder()
	srv.serveCodeBundlesLocalAs(rec, codeFlowCfgRequest(codeBundlesPath, `{"query":"wire"}`, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeScanFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if fake.runs.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: graph runs %d core hits %d, want 0 and 0", fake.runs.Load(), core.hits)
	}
}

// TestCodeBundlesOnGateMatrix pins the untouched wave gate on the ON
// lane: foreign credential classes relay to core, credential-less
// and junk-cookie callers get the dest 401, and neither reaches the
// graph.
func TestCodeBundlesOnGateMatrix(t *testing.T) {
	t.Parallel()

	deps, fake := codeBundlesDeps(nil)
	_, production, core, _ := codeBundlesServer(t, buildCodeBundlesHandler(deps), nil)
	for _, header := range []map[string]string{
		{"Authorization": "Bearer [REDACTED]"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodPost, codeBundlesPath, strings.NewReader(`{"query":"wire"}`))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		production.ServeHTTP(rec, req)
		if core.hits != before+1 || rec.Body.String() != core.body {
			t.Errorf("%v: core hits +%d body %q, want an explicit relay", header, core.hits-before, rec.Body.String())
		}
	}
	for _, cookie := range []string{"", "theme=dark"} {
		req := httptest.NewRequest(http.MethodPost, codeBundlesPath, strings.NewReader(`{"query":"wire"}`))
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		before := core.hits
		production.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("cookie %q: %d with core hits +%d, want the dest 401", cookie, rec.Code, core.hits-before)
		}
	}
	if fake.runs.Load() != 0 {
		t.Errorf("graph runs = %d, want 0 (no shared-key call)", fake.runs.Load())
	}
}

// TestCodeBundlesBudgetExpiryAnswersRetryable503 pins the lane's own
// budget message: a library that returns without writing after the
// request budget expired gets the retryable 503 (503 + Retry-After
// + the fixed budget message with reason timeout), never an
// implicit empty 200, and the answer files local_retryable_503. An
// already-expired parent context makes the budget expire
// deterministically.
func TestCodeBundlesBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeBundlesServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := codeFlowCfgRequest(codeBundlesPath, `{"query":"wire"}`, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeBundlesLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeBundlesBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the bundles budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches[codeScanFamily][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_scan native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}

	// A silent library whose budget has NOT expired keeps the
	// implicit empty 200 and files local_ok.
	rec = httptest.NewRecorder()
	srv.serveCodeBundlesLocalAs(rec, codeFlowCfgRequest(codeBundlesPath, `{"query":"wire"}`, ""), true)
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("silent in-budget = %d Retry-After %q, want the implicit 200", rec.Code, rec.Header().Get("Retry-After"))
	}
	if got := tel.snapshot().dispatches[codeScanFamily][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_scan native local_ok after in-budget silence = %d, want 1", got)
	}
}

// TestCodeBundlesOnFilesLocalOutcome pins the telemetry filing: the
// ON success files local_ok on the native lane for the code_scan
// family, never a core outcome.
func TestCodeBundlesOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	deps, _ := codeBundlesDeps(nil)
	_, production, _, _ := codeBundlesServer(t, buildCodeBundlesHandler(deps), tel)
	rec := serveCodeFlowCfg(production, codeBundlesPath, `{"query":"wire"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	snap := tel.snapshot()
	if got := snap.dispatches[codeScanFamily][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_scan native local_ok = %d, want 1", got)
	}
	if got := snap.dispatches[codeScanFamily][viaNative][outcomeCoreOK]; got != 0 {
		t.Errorf("code_scan native core_ok = %d, want 0", got)
	}
}

// TestCodeBundlesProofRead is the P-READ proof for the bundles lane:
// the shared-key ON success emits the two neo4j/read spans from the
// anchor plus version-count legs through the production-shaped span
// path (the fake graph emits none of its own), the credential-less
// denial stays span-silent, and every leg has zero core-origin
// calls.
func TestCodeBundlesProofRead(t *testing.T) {
	t.Parallel()

	deps, _ := codeBundlesDeps(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeBundlesCompute(true).
		WithCodeBundlesHandler(buildCodeBundlesHandler(deps))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	production := srv.codeScanReadGate(http.HandlerFunc(srv.serveCodeBundlesRouted))
	handler := withStoreSpanRecorder(rec, production)

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "bundles local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeBundlesPath, Credential: "valid", Body: `{"query":"wire"}`}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 2, Max: 2}},
		},
		{
			Name: "bundles denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeBundlesPath, Credential: "missing", Body: `{"query":"wire"}`}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
