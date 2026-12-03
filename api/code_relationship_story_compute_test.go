// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code relationship-story flag-gated local compute (satellite
// eshu-hq/eshu-api#391, epic #69): the dark lane for POST
// /api/v0/code/relationships/story on the pattern the relationships
// lane (#390) proved. The route keeps its G-b wave entry
// (api/relationship_wave.go) and the registerRelationshipWave loop;
// only the terminal behind the untouched wave gate changes,
// through relationshipWaveTerminal
// (api/relationship_wave_terminal.go), and only for
// /code/relationships/story — /code/relationships (#390) keeps its
// own leaf on the same gate.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveRelationshipTerminated, the core forward, and
// the handler is never touched. Flag ON serves the shared-key class
// locally through the lane core below: the pinned coreserve story
// mount (MountCodeRelationshipStory over the passed-in
// already-opened stores, ContentRelationships always the
// non-nil production builder) answers in-process with zero
// core-origin HTTP calls. Byte parity comes from running core code:
// this lane owns no SQL and no handler bytes.
//
// Named divergences, pinned by tests: the entity-anchored story
// resolves without a content store (the synthetic entity carries
// the entity_id, so the graph leg answers the empty story page,
// exactly as the directly mounted handler does); the no-graph
// fallback answers core's unavailable 503; the slash twin gets the
// library mux's 404, as core's own mux answers it; the 30 s budget
// answers the retryable 503 when the library returns without
// writing after expiry. The base-route sibling stays byte-identical
// on the forward in both flag positions.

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

// errTestSentinel is the canned graph failure the fail-closed test
// drives through the stub.
var errTestSentinel = errors.New("test graph failure")

// codeRelationshipStoryCanonicalBody names one entity by id with
// the INHERITS type and no other selector: the repository selector
// stays out of the path and the graph stub decides the answer (nil
// rows → resolved 200 with the empty story page).
const codeRelationshipStoryCanonicalBody = `{"entity_id":"class-a","relationship_type":"INHERITS"}`

// codeRelationshipStoryGraphStub is the read-only graph double for
// the story lane: Run answers no rows (both directions find
// nothing), RunSingle answers nil. Every call files a neo4j/read
// span on the request context, so the P-READ proof observes the
// store read through the production request path with zero core
// contact.
type codeRelationshipStoryGraphStub struct {
	runs      atomic.Int32
	singles   atomic.Int32
	emitSpans bool
	failRun   bool
}

func (s *codeRelationshipStoryGraphStub) Run(ctx context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	if s.emitSpans {
		RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "relationship story graph run"})
	}
	s.runs.Add(1)
	if s.failRun {
		return nil, errTestSentinel
	}
	return nil, nil
}

func (s *codeRelationshipStoryGraphStub) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	if s.emitSpans {
		RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "relationship story graph row"})
	}
	s.singles.Add(1)
	return nil, nil
}

// codeRelationshipStoryHandler mounts the story handler the lane
// serves: the lane's own builder over the stub graph and no content
// store, so the entity-anchored story answers the resolved empty
// page exactly as the directly mounted handler does.
func codeRelationshipStoryHandler(t *testing.T, stub *codeRelationshipStoryGraphStub) http.Handler {
	t.Helper()
	handler, err := BuildCodeRelationshipStoryHandler(coreserve.GraphBackendNeo4j, coreserve.CodeRelationshipsDeps{
		Neo4j: stub,
	})
	if err != nil {
		t.Fatalf("BuildCodeRelationshipStoryHandler: %v", err)
	}
	return handler
}

// codeRelationshipStoryReference mounts the pinned coreserve story
// handler directly over the same stub: the reference bytes the lane
// must reproduce, with core's shared principal injected the way the
// local lane injects it.
func codeRelationshipStoryReference(t *testing.T, stub *codeRelationshipStoryGraphStub, body, accept string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeRelationshipStory(mux, coreserve.CodeRelationshipsDeps{
		GraphBackend:         coreserve.GraphBackendNeo4j,
		Neo4j:                stub,
		ContentRelationships: coreserve.NewCodeContentRelationshipBuilder(),
	}); err != nil {
		t.Fatalf("MountCodeRelationshipStory: %v", err)
	}
	req := relationshipAuthedPost(relationshipStoryPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// codeRelationshipStoryServer builds a server with the lane ON over
// handler, a live stub core, and a counting transport. A nil
// handler leaves the lane unconfigured.
func codeRelationshipStoryServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeRelationshipStoryCompute(true)
	if handler != nil {
		srv.WithCodeRelationshipStoryHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// TestCodeRelationshipStoryComputeFlagParses pins the flag forms and
// that no sibling flag enables this lane.
func TestCodeRelationshipStoryComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeRelationshipStoryComputeEnvVar != "ESHU_API_CODE_RELATIONSHIPS_STORY_COMPUTE" {
		t.Fatalf("flag name = %q", CodeRelationshipStoryComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeRelationshipStoryComputeEnabled(func(key string) string {
			if key == CodeRelationshipStoryComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{CodeFlowCfgSummaryComputeEnvVar, CodeFlowTaintPathComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeRelationshipStoryComputeEnabled(only) {
			t.Errorf("%s must not enable the story lane", sibling)
		}
	}
	t.Setenv(CodeRelationshipStoryComputeEnvVar, "")
	if CodeRelationshipStoryComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeRelationshipStoryCensus is the static half of the zero-core
// claim for the ON lane.
func TestCodeRelationshipStoryCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/relationships/story", Handler: "Server.serveCodeRelationshipStoryLocal", Credential: "shared-key"},
	})
}

// TestCodeRelationshipStoryOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve story handler in
// both negotiated shapes plus the v1 alias, two graph reads (both
// directions) per call, and no core contact. The stub answers no
// rows, so the reference answer is the resolved empty story page —
// asserted here, never invented.
func TestCodeRelationshipStoryOnServesLocally(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipStoryGraphStub{emitSpans: true}
	_, production, core, counter := codeRelationshipStoryServer(t, codeRelationshipStoryHandler(t, stub), nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{relationshipStoryPath, ""},
		{relationshipStoryPath, EnvelopeMIME},
		{"/api/v1/code/relationships/story", ""},
	} {
		want := codeRelationshipStoryReference(t, &codeRelationshipStoryGraphStub{}, codeRelationshipStoryCanonicalBody, tc.accept)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"status":"resolved"`) {
			t.Fatalf("reference answer = %d %q, want a resolved 200 story page", want.Code, want.Body.String())
		}
		before := stub.runs.Load()
		rec := httptest.NewRecorder()
		production.ServeHTTP(rec, relationshipAuthedPost(tc.target, codeRelationshipStoryCanonicalBody, tc.accept))
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := stub.runs.Load() - before; got != 2 {
			t.Errorf("%s: graph reads = %d, want 2 (both directions)", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "story ON success")

	slash := httptest.NewRecorder()
	production.ServeHTTP(slash, relationshipAuthedPost(relationshipStoryPath+"/", codeRelationshipStoryCanonicalBody, ""))
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeRelationshipStoryOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes. The base
// sibling relays in every flag position (it is #390's lane).
func TestCodeRelationshipStoryOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipStoryGraphStub{}
	srv, production, core, counter := codeRelationshipStoryServer(t, codeRelationshipStoryHandler(t, stub), nil)
	srv.WithCodeRelationshipStoryCompute(false)

	off := httptest.NewRecorder()
	production.ServeHTTP(off, relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, ""))
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || stub.runs.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, graph reads %d; want 1, 1, 0", core.hits, counter.Calls(), stub.runs.Load())
	}

	base := httptest.NewRecorder()
	production.ServeHTTP(base, relationshipAuthedPost(relationshipPath, relationshipBodies[0], ""))
	if base.Code != http.StatusOK || base.Body.String() != core.body {
		t.Fatalf("base ON-lane = %d %q, want the relayed core 200 (untouched by #391)", base.Code, base.Body.String())
	}

	srv.WithCodeRelationshipStoryCompute(true)
	on := httptest.NewRecorder()
	production.ServeHTTP(on, relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, ""))
	if on.Code != http.StatusOK || core.hits != 2 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	baseOn := httptest.NewRecorder()
	production.ServeHTTP(baseOn, relationshipAuthedPost(relationshipPath, relationshipBodies[0], ""))
	if baseOn.Code != http.StatusOK || baseOn.Body.String() != core.body || core.hits != 3 {
		t.Errorf("base flag-ON = %d %q (core hits %d), want the relayed core 200", baseOn.Code, baseOn.Body.String(), core.hits)
	}

	srv.WithCodeRelationshipStoryCompute(false)
	back := httptest.NewRecorder()
	production.ServeHTTP(back, relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, ""))
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 4 || stub.runs.Load() != 2 {
		t.Errorf("rollback = %d %q (core hits %d, graph reads %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, stub.runs.Load())
	}
}

// TestCodeRelationshipStoryOnGraphErrorFailsClosed pins the
// answer order on a failing graph: the lane answers core's fixed
// failure message byte for byte with the direct mount, and zero
// core contact.
func TestCodeRelationshipStoryOnGraphErrorFailsClosed(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipStoryGraphStub{failRun: true}
	_, production, core, counter := codeRelationshipStoryServer(t, codeRelationshipStoryHandler(t, stub), nil)
	want := codeRelationshipStoryReference(t, &codeRelationshipStoryGraphStub{failRun: true}, codeRelationshipStoryCanonicalBody, "")
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, ""))
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("graph error: %d %q, want core's answer %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("graph error: core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "graph error")
}

// TestCodeRelationshipStoryOnNoGraphFailsClosed pins the
// no-graph answer order: with no graph store the lane answers
// core's unavailable 503 byte for byte with the direct mount, and
// zero core contact.
func TestCodeRelationshipStoryOnNoGraphFailsClosed(t *testing.T) {
	t.Parallel()

	nilHandler, err := BuildCodeRelationshipStoryHandler(coreserve.GraphBackendNeo4j, coreserve.CodeRelationshipsDeps{})
	if err != nil {
		t.Fatalf("BuildCodeRelationshipStoryHandler with no stores: %v", err)
	}
	_, production, core, counter := codeRelationshipStoryServer(t, nilHandler, nil)
	mux := http.NewServeMux()
	if err := coreserve.MountCodeRelationshipStory(mux, coreserve.CodeRelationshipsDeps{
		GraphBackend:         coreserve.GraphBackendNeo4j,
		ContentRelationships: coreserve.NewCodeContentRelationshipBuilder(),
	}); err != nil {
		t.Fatalf("MountCodeRelationshipStory: %v", err)
	}
	req := relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, "")
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	want := httptest.NewRecorder()
	mux.ServeHTTP(want, req)
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, ""))
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("no graph: %d %q, want core's answer %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no graph: core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "no graph")
}

// TestCodeRelationshipStoryOnUnconfiguredFailsClosed pins the
// unconfigured shape: no handler answers the dest local 503 with
// zero core contact, never falling back to core (ADR-0002 binary
// ownership).
func TestCodeRelationshipStoryOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeRelationshipStoryServer(t, nil, nil)
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}
}

// TestCodeRelationshipStoryProofRead is the P-READ proof for the
// lane: the shared-key ON success emits two neo4j/read spans from
// the production graph path (both directions) and every leg has
// zero core-origin calls.
func TestCodeRelationshipStoryProofRead(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipStoryGraphStub{emitSpans: true}
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeRelationshipStoryCompute(true).
		WithCodeRelationshipStoryHandler(codeRelationshipStoryHandler(t, stub))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "story local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: relationshipStoryPath, Credential: "valid", Body: codeRelationshipStoryCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 2, Max: 2}},
		},
		{
			Name: "story denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: relationshipStoryPath, Credential: "missing", Body: codeRelationshipStoryCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeRelationshipStoryBudgetExpiryAnswersRetryable503 pins the
// lane's own budget message: a library that returns without
// writing after the request budget expired gets the retryable 503
// carrying the story fixed message (not a sibling lane's), and
// files local_retryable_503.
func TestCodeRelationshipStoryBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeRelationshipStoryServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeRelationshipStoryLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeRelationshipStoryBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the story budget message with reason timeout", body)
	}
	if strings.Contains(rec.Body.String(), codeFlowCfgSummaryBudgetMessage) ||
		strings.Contains(rec.Body.String(), codeFlowTaintPathBudgetMessage) {
		t.Errorf("expiry body carries a sibling lane budget message: %q", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["code_relationships"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_relationships native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeRelationshipStoryUnconfiguredMessageText pins the lane's
// own unconfigured-503 message text (not a sibling lane's).
func TestCodeRelationshipStoryUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeRelationshipStoryServer(t, nil, nil)
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code relationship story compute is not configured") {
		t.Errorf("no handler body = %q, want the story unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeRelationshipStoryDenyBranch pins the family authorizer deny
// on the lane: the documented 403 with zero graph reads and zero
// core contact (reached only through the As seam today, as on the
// flow lanes and #390).
func TestCodeRelationshipStoryDenyBranch(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipStoryGraphStub{}
	srv, _, core, _ := codeRelationshipStoryServer(t, codeRelationshipStoryHandler(t, stub), nil)
	rec := httptest.NewRecorder()
	srv.serveCodeRelationshipStoryLocalAs(rec, relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), relationshipFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if stub.runs.Load() != 0 || stub.singles.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: graph reads %d/%d core hits %d, want 0 and 0", stub.runs.Load(), stub.singles.Load(), core.hits)
	}
}

// TestBuildCodeRelationshipStoryHandlerDefaultsBuilder pins the
// upstream fail-closed contract at the builder: deps without an
// explicit ContentRelationships still mount the non-nil production
// builder, and the mount registers ONLY the story route (the base
// sibling stays 404 on the same mux).
func TestBuildCodeRelationshipStoryHandlerDefaultsBuilder(t *testing.T) {
	t.Parallel()

	if coreserve.NewCodeContentRelationshipBuilder() == nil {
		t.Fatal("NewCodeContentRelationshipBuilder() = nil, want the non-nil production builder")
	}
	stub := &codeRelationshipStoryGraphStub{}
	handler, err := BuildCodeRelationshipStoryHandler(coreserve.GraphBackendNeo4j, coreserve.CodeRelationshipsDeps{
		Neo4j: stub,
	})
	if err != nil {
		t.Fatalf("BuildCodeRelationshipStoryHandler: %v", err)
	}
	rec := httptest.NewRecorder()
	req := relationshipAuthedPost(relationshipStoryPath, codeRelationshipStoryCanonicalBody, "")
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("story status = %d, want 200 (builder must default, not fail closed)", rec.Code)
	}

	other := httptest.NewRecorder()
	handler.ServeHTTP(other, relationshipAuthedPost(relationshipPath, relationshipBodies[0], ""))
	if other.Code != http.StatusNotFound {
		t.Errorf("base status = %d, want 404 (builder mounts only #391, never #390)", other.Code)
	}
}
