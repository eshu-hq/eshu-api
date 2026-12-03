// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-imports-investigate flag-gated lane matrix (satellite
// eshu-hq/eshu-api#387, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve imports-investigate mount (v0.8.0
// MountCodeImportsInvestigate over a scripted graph fake), and the
// unconfigured fail-closed shapes. The canonical "repo-1" selector
// short-circuits without touching any store, so the imports_by_file
// list read is exactly one bounded Neo4j run; the fake records the
// same (neo4j, read) span the production runner records, which the
// P-READ proof asserts. Byte parity comes from running core code:
// this lane owns no SQL and no handler bytes. Named divergences
// mirror the flow pilot: Content is nil (a name/slug selector
// answers core's 400 where prod resolves it); the slash twin gets
// the library 404; the 30 s budget answers the retryable 503 when
// the library returns without writing after expiry.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// importsInvestigateGraphFake is the test stand-in for the
// production graphread adapter plus Neo4j: it answers the
// imports_by_file list read with two edges and counts bounded
// reads. Each Run or RunSingle records one (neo4j, read) span
// through the request context, the same span the production
// graphread runner records per bounded read, so the P-READ proof
// asserts a span the lane actually issued. Content stays nil on
// the canonical path: the "repo-1" selector is canonical and
// short-circuits before any store, and the direct import branch
// performs no content enrichment.
type importsInvestigateGraphFake struct {
	calls atomic.Int32
	rows  func() []map[string]any
}

func (f *importsInvestigateGraphFake) Run(ctx context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	f.calls.Add(1)
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "imports list"})
	return f.rows(), nil
}

func (f *importsInvestigateGraphFake) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	f.calls.Add(1)
	RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "imports single"})
	return nil, nil
}

// importsInvestigateListRows is the ranked page the fake serves:
// two import edges, so the default-limit page is complete
// (count 2, truncated false).
func importsInvestigateListRows() []map[string]any {
	return []map[string]any{
		{"repo_id": "repo-1", "repo_name": "payments", "source_file": "app/main.py", "source_name": "main.py", "language": "python", "target_module": "os", "imported_name": "path", "alias": nil, "line_number": int64(3)},
		{"repo_id": "repo-1", "repo_name": "payments", "source_file": "app/worker.py", "source_name": "worker.py", "language": "python", "target_module": "json", "imported_name": "dumps", "alias": nil, "line_number": int64(7)},
	}
}

// importsInvestigateCanonicalBody is the valid list request: a
// canonical repository id defaulting to imports_by_file.
const importsInvestigateCanonicalBody = `{"repo_id":"repo-1"}`

// importsInvestigateScanHandler mounts the real coreserve
// imports-investigate handler over graph through the production
// builder (api/code_imports_investigate_compute.go): the handler
// family the boot attaches. A nil graph is the unconfigured reader:
// upstream MountCodeImportsInvestigate carries no nil-Neo4j guard
// and would dispatch on a nil reader, so the builder refuses and
// returns nil instead — never call any Mount on a nil graph. The
// flag-ON lane then answers the dest local 503 through the
// handler-nil branch, never a forward and never a panic. Content is
// nil in this lane (the canonical id short-circuits the selector).
func importsInvestigateScanHandler(t *testing.T, graph *importsInvestigateGraphFake) http.Handler {
	t.Helper()
	if graph == nil {
		return nil
	}
	handler := codeImportsInvestigateHandler(coreserve.CodeGraphScanDeps{Neo4j: graph})
	if handler == nil {
		t.Fatal("codeImportsInvestigateHandler over a scripted graph returned nil, want the mounted lane")
	}
	return handler
}

// importsInvestigateLaneServer builds a server with the imports
// lane ON over handler, a live stub core, and a counting
// transport. A nil handler leaves the lane unconfigured.
func importsInvestigateLaneServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeImportsInvestigateCompute(true)
	if handler != nil {
		srv.WithCodeImportsInvestigateHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, core, counter
}

// importsInvestigateLaneChain drives the production mux: srv.Handler
// wires registerCodeScanWave, whose per-entry terminal
// (codeScanWaveTerminal) puts imports/investigate behind the flag
// switch while siblings stay terminated. ON legs drive this chain
// so the tests prove the production registration, not the routed
// func in isolation.
func importsInvestigateLaneChain(srv *Server, rec *RecordingStoreSpans) http.Handler {
	chain := srv.Handler(DefaultV0Sunset)
	if rec == nil {
		return chain
	}
	return withStoreSpanRecorder(rec, chain)
}

// importsInvestigateRequest builds one shared-key imports POST.
func importsInvestigateRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveImportsInvestigate sends one shared-key imports POST through handler.
func serveImportsInvestigate(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, importsInvestigateRequest(target, body, accept))
	return rec
}

// importsInvestigateReferenceAnswer is what the pinned coreserve
// imports handler writes for body when mounted directly, with
// core's shared principal injected the way the local lane injects
// it.
func importsInvestigateReferenceAnswer(t *testing.T, body, accept string) *httptest.ResponseRecorder {
	t.Helper()
	handler := importsInvestigateScanHandler(t, &importsInvestigateGraphFake{rows: importsInvestigateListRows})
	req := importsInvestigateRequest(codeImportsInvestigatePath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestCodeScanImportsInvestigateComputeFlagParses pins the flag literal and
// forms, and that no sibling compute flag enables this lane.
func TestCodeScanImportsInvestigateComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeScanImportsInvestigateComputeEnvVar != "ESHU_API_CODE_SCAN_IMPORTS_INVESTIGATE_COMPUTE" {
		t.Fatalf("flag name = %q", CodeScanImportsInvestigateComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeScanImportsInvestigateComputeEnabled(func(key string) string {
			if key == CodeScanImportsInvestigateComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowPdgSummaryComputeEnvVar, CodeFlowReachingDefComputeEnvVar, CodeFlowTaintPathComputeEnvVar, AuthComputeEnvVar, DeltaUnionComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeScanImportsInvestigateComputeEnabled(only) {
			t.Errorf("%s must not enable the imports-investigate lane", sibling)
		}
	}
	t.Setenv(CodeScanImportsInvestigateComputeEnvVar, "")
	if CodeScanImportsInvestigateComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeScanImportsInvestigateCensus is the static half of the zero-core
// claim for the imports ON lane.
func TestCodeScanImportsInvestigateCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/imports/investigate", Handler: "Server.serveCodeImportsInvestigateLocal", Credential: "shared-key"},
	})
}

// TestCodeScanImportsInvestigateOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve imports handler
// in both negotiated shapes plus the v1 alias, one bounded graph
// read per call, and no core contact.
func TestCodeScanImportsInvestigateOnServesLocally(t *testing.T) {
	t.Parallel()

	graph := &importsInvestigateGraphFake{rows: importsInvestigateListRows}
	handler := importsInvestigateScanHandler(t, graph)
	srv, core, counter := importsInvestigateLaneServer(t, handler, nil)
	chain := importsInvestigateLaneChain(srv, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeImportsInvestigatePath, ""},
		{codeImportsInvestigatePath, EnvelopeMIME},
		{codeImportsInvestigatePath, "application/json"},
		{"/api/v1/code/imports/investigate", ""},
	} {
		want := importsInvestigateReferenceAnswer(t, importsInvestigateCanonicalBody, tc.accept)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"count":2`) {
			t.Fatalf("reference answer = %d %q, want a 200 two-edge page", want.Code, want.Body.String())
		}
		before := graph.calls.Load()
		rec := serveImportsInvestigate(chain, tc.target, importsInvestigateCanonicalBody, tc.accept)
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
	counter.AssertZero(t, "imports-investigate ON success")

	slash := serveImportsInvestigate(chain, codeImportsInvestigatePath+"/", importsInvestigateCanonicalBody, "")
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeScanImportsInvestigateOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes.
func TestCodeScanImportsInvestigateOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	graph := &importsInvestigateGraphFake{rows: importsInvestigateListRows}
	handler := importsInvestigateScanHandler(t, graph)
	srv, core, counter := importsInvestigateLaneServer(t, handler, nil)
	srv.WithCodeImportsInvestigateCompute(false)
	chain := importsInvestigateLaneChain(srv, nil)

	off := serveImportsInvestigate(chain, codeImportsInvestigatePath, importsInvestigateCanonicalBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || graph.calls.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, bounded reads %d; want 1, 1, 0", core.hits, counter.Calls(), graph.calls.Load())
	}

	srv.WithCodeImportsInvestigateCompute(true)
	if on := serveImportsInvestigate(chain, codeImportsInvestigatePath, importsInvestigateCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Errorf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeImportsInvestigateCompute(false)
	back := serveImportsInvestigate(chain, codeImportsInvestigatePath, importsInvestigateCanonicalBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || graph.calls.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, bounded reads %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, graph.calls.Load())
	}
}

// TestCodeScanImportsInvestigateOnUnconfiguredFailsClosed pins the two
// unconfigured shapes: no handler attached (the dest local 503 with
// the lane's own message) and no core origin (the standing local
// 503), both with zero bounded reads and zero core contact.
func TestCodeScanImportsInvestigateOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	srv, core, _ := importsInvestigateLaneServer(t, nil, nil)
	chain := importsInvestigateLaneChain(srv, nil)
	rec := serveImportsInvestigate(chain, codeImportsInvestigatePath, importsInvestigateCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code imports-investigate compute is not configured") {
		t.Errorf("no handler body = %q, want the imports unconfigured message", rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	graph := &importsInvestigateGraphFake{rows: importsInvestigateListRows}
	handler := importsInvestigateScanHandler(t, graph)
	bare := NewServer("", skeletonTestKey).WithCodeImportsInvestigateCompute(true).WithCodeImportsInvestigateHandler(handler)
	bareChain := importsInvestigateLaneChain(bare, nil)
	rec = serveImportsInvestigate(bareChain, codeImportsInvestigatePath, importsInvestigateCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no origin = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if graph.calls.Load() != 0 {
		t.Errorf("no origin: bounded reads = %d, want 0", graph.calls.Load())
	}
}

// TestCodeScanImportsInvestigateNilReaderRefusesLocal503 pins the
// nil-Neo4j rule: upstream MountCodeImportsInvestigate carries no nil
// guard, so the lane builder refuses to mount and leaves the
// handler nil — flag-ON answers the dest local 503, never a
// forward and never a mount over a nil reader.
func TestCodeScanImportsInvestigateNilReaderRefusesLocal503(t *testing.T) {
	t.Parallel()

	if got := importsInvestigateScanHandler(t, nil); got != nil {
		t.Fatalf("nil graph builder = %#v, want nil (refuse, never mount)", got)
	}
	srv, core, _ := importsInvestigateLaneServer(t, nil, nil)
	chain := importsInvestigateLaneChain(srv, nil)
	rec := serveImportsInvestigate(chain, codeImportsInvestigatePath, importsInvestigateCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core.hits)
	}
}

// TestCodeScanImportsInvestigateBuilderRefusesNilReader pins the
// production builder rule the flow lanes do not need: the
// imports-investigate seam has no upstream nil-graph guard, so a nil
// Neo4j must never be dispatched into a mount. The builder returns
// nil, leaving the lane handler nil so flag-ON answers the dest
// local 503 instead of panicking or forwarding.
func TestCodeScanImportsInvestigateBuilderRefusesNilReader(t *testing.T) {
	t.Parallel()

	if got := codeImportsInvestigateHandler(coreserve.CodeGraphScanDeps{}); got != nil {
		t.Errorf("nil Neo4j builder = %#v, want nil (never dispatch a nil reader)", got)
	}
	if got := codeImportsInvestigateHandler(coreserve.CodeGraphScanDeps{Neo4j: &importsInvestigateGraphFake{rows: importsInvestigateListRows}}); got == nil {
		t.Error("scripted-graph builder = nil, want the mounted lane")
	}
}

// TestCodeScanImportsInvestigateDenyBranch pins the family authorizer deny
// on the imports lane: the documented scan 403 with zero bounded
// reads (reached only through the As seam today).
func TestCodeScanImportsInvestigateDenyBranch(t *testing.T) {
	t.Parallel()

	graph := &importsInvestigateGraphFake{rows: importsInvestigateListRows}
	handler := importsInvestigateScanHandler(t, graph)
	srv, core, _ := importsInvestigateLaneServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeImportsInvestigateLocalAs(rec, importsInvestigateRequest(codeImportsInvestigatePath, importsInvestigateCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeScanFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if graph.calls.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: bounded reads %d core hits %d, want 0 and 0", graph.calls.Load(), core.hits)
	}
}

// TestCodeScanImportsInvestigateOnGateMatrix pins the untouched wave gate on
// the ON lane: foreign credential classes relay to core,
// credential-less and junk-cookie callers get the dest 401, and
// neither reaches the store.
func TestCodeScanImportsInvestigateOnGateMatrix(t *testing.T) {
	t.Parallel()

	graph := &importsInvestigateGraphFake{rows: importsInvestigateListRows}
	handler := importsInvestigateScanHandler(t, graph)
	srv, core, _ := importsInvestigateLaneServer(t, handler, nil)
	chain := importsInvestigateLaneChain(srv, nil)
	for _, header := range []map[string]string{
		{"Authorization": "Bearer [REDACTED]"},
		{"Cookie": "eshu_session=sess_123"},
	} {
		req := httptest.NewRequest(http.MethodPost, codeImportsInvestigatePath, strings.NewReader(importsInvestigateCanonicalBody))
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
		req := httptest.NewRequest(http.MethodPost, codeImportsInvestigatePath, strings.NewReader(importsInvestigateCanonicalBody))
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

// TestCodeScanImportsInvestigateBudgetExpiryAnswersRetryable503 pins the
// 30 s budget divergence: a library that returns without writing
// after the request budget expired gets the retryable 503 carrying
// the imports fixed message (never an implicit empty 200), and
// files local_retryable_503. An already-expired parent context makes
// the budget expire deterministically.
func TestCodeScanImportsInvestigateBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, core, _ := importsInvestigateLaneServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := importsInvestigateRequest(codeImportsInvestigatePath, importsInvestigateCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeImportsInvestigateLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeImportsInvestigateBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the imports budget message with reason timeout", body)
	}
	if got := tel.snapshot().dispatches["code_scan"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_scan native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeScanImportsInvestigateOnFilesLocalOutcome pins the telemetry
// filing: the ON success files local_ok on the native lane for the
// code_scan family (core latency 0 by construction of the local
// filing), never a core outcome.
func TestCodeScanImportsInvestigateOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	graph := &importsInvestigateGraphFake{rows: importsInvestigateListRows}
	handler := importsInvestigateScanHandler(t, graph)
	srv, _, _ := importsInvestigateLaneServer(t, handler, tel)
	chain := importsInvestigateLaneChain(srv, nil)
	rec := serveImportsInvestigate(chain, codeImportsInvestigatePath, importsInvestigateCanonicalBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_scan"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_scan native local_ok = %d, want 1", got)
	}
	if got := snap.dispatches["code_scan"][viaNative][outcomeCoreOK]; got != 0 {
		t.Errorf("code_scan native core_ok = %d, want 0", got)
	}
}

// TestCodeScanImportsInvestigateProofRead is the P-READ proof for the
// imports lane: the shared-key ON success emits one (neo4j, read)
// span from the bounded list read and every leg has zero core-origin
// calls.
func TestCodeScanImportsInvestigateProofRead(t *testing.T) {
	t.Parallel()

	graph := &importsInvestigateGraphFake{rows: importsInvestigateListRows}
	handler := importsInvestigateScanHandler(t, graph)
	srv, _, _ := importsInvestigateLaneServer(t, handler, nil)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	chain := importsInvestigateLaneChain(srv, rec)

	RunProof(t, chain, counter, rec, []ProofCase{
		{
			Name: "imports local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeImportsInvestigatePath, Credential: "valid", Body: importsInvestigateCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "imports denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeImportsInvestigatePath, Credential: "missing", Body: importsInvestigateCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
