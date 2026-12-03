// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code relationships flag-gated local compute (satellite
// eshu-hq/eshu-api#390, epic #69): the dark lane for POST
// /api/v0/code/relationships on the pattern the code-flow lanes
// proved. The route keeps its G-b wave entry
// (api/relationship_wave.go) and the registerRelationshipWave loop;
// only the terminal behind the untouched wave gate changes,
// through relationshipWaveTerminal
// (api/relationship_wave_terminal.go), and only for
// /code/relationships — /code/relationships/story (#391) keeps its
// terminated forward on the same gate.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveRelationshipTerminated, the core forward, and
// the handler is never touched. Flag ON serves the shared-key class
// locally through the lane core below: the pinned coreserve
// relationships mount (MountCodeRelationships over the passed-in
// already-opened stores, ContentRelationships always the
// non-nil production builder) answers in-process with zero
// core-origin HTTP calls. Byte parity comes from running core code:
// this lane owns no SQL and no handler bytes.
//
// Named divergences, pinned by tests: the no-graph/no-content
// fallback answers core's 404 (unknown entity), exactly as the
// directly mounted handler does; the slash twin gets the library
// mux's 404, as core's own mux answers it; the 30 s budget answers
// the retryable 503 when the library returns without writing after
// expiry. The story sibling stays byte-identical on the forward in
// both flag positions.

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

// codeRelationshipsCanonicalBody names one entity by id with no
// other selector: the repository selector stays out of the path and
// the graph stub decides the answer (row → direct 200, nil →
// content fallback).
const codeRelationshipsCanonicalBody = `{"entity_id":"e1"}`

// codeRelationshipsGraphStub is the read-only graph double for the
// relationships lane: Run answers no rows (the traversal finds
// nothing), RunSingle answers the canned row (or nil for the
// fallback/404 leg). Every call files a neo4j/read span on the
// request context, so the P-READ proof observes the store read
// through the production request path with zero core contact.
type codeRelationshipsGraphStub struct {
	row       map[string]any
	singles   atomic.Int32
	runs      atomic.Int32
	emitSpans bool
}

func (s *codeRelationshipsGraphStub) Run(ctx context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	if s.emitSpans {
		RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "relationships graph run"})
	}
	s.runs.Add(1)
	return nil, nil
}

func (s *codeRelationshipsGraphStub) RunSingle(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
	if s.emitSpans {
		RecordStoreSpan(ctx, StoreSpan{System: StoreSystemNeo4j, Operation: StoreOpRead, Name: "relationships graph row"})
	}
	s.singles.Add(1)
	if s.row == nil {
		return nil, nil
	}
	return s.row, nil
}

// codeRelationshipsGraphRow is the canned direct-graph answer: a
// fully identified Function entity, so repo-identity hydration and
// content enrichment (both nil-store tolerant) pass through without
// a store.
func codeRelationshipsGraphRow() map[string]any {
	return map[string]any{
		"id":                 "e1",
		"name":               "handleWire",
		"labels":             []any{"Function"},
		"file_path":          "src/wire/handler.go",
		"repo_id":            "repo-1",
		"repo_name":          "wire",
		"language":           "go",
		"start_line":         3,
		"end_line":           9,
		"outgoing":           []any{map[string]any{"target_id": "e2", "type": "CALLS"}},
		"incoming":           []any{},
		"outgoing_truncated": false,
		"incoming_truncated": false,
	}
}

// codeRelationshipsHandler mounts the relationships handler the
// lane serves: the lane's own builder over the stub graph and no
// content store, so the graph leg answers locally and the missing
// leg falls back exactly as the directly mounted handler does.
func codeRelationshipsHandler(t *testing.T, stub *codeRelationshipsGraphStub) http.Handler {
	t.Helper()
	handler, err := BuildCodeRelationshipsHandler(coreserve.GraphBackendNeo4j, coreserve.CodeRelationshipsDeps{
		Neo4j: stub,
	})
	if err != nil {
		t.Fatalf("BuildCodeRelationshipsHandler: %v", err)
	}
	return handler
}

// codeRelationshipsReference mounts the pinned coreserve handler
// directly over the same stub: the reference bytes the lane must
// reproduce, with core's shared principal injected the way the
// local lane injects it.
func codeRelationshipsReference(t *testing.T, stub *codeRelationshipsGraphStub, body, accept string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountCodeRelationships(mux, coreserve.CodeRelationshipsDeps{
		GraphBackend:         coreserve.GraphBackendNeo4j,
		Neo4j:                stub,
		ContentRelationships: coreserve.NewCodeContentRelationshipBuilder(),
	}); err != nil {
		t.Fatalf("MountCodeRelationships: %v", err)
	}
	req := relationshipAuthedPost(relationshipPath, body, accept)
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// codeRelationshipsServer builds a server with the lane ON over
// handler, a live stub core, and a counting transport. A nil
// handler leaves the lane unconfigured.
func codeRelationshipsServer(t *testing.T, handler http.Handler, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCodeRelationshipsCompute(true)
	if handler != nil {
		srv.WithCodeRelationshipsHandler(handler)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// TestCodeRelationshipsComputeFlagParses pins the flag forms and
// that no sibling flag enables this lane.
func TestCodeRelationshipsComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeRelationshipsComputeEnvVar != "ESHU_API_CODE_RELATIONSHIPS_COMPUTE" {
		t.Fatalf("flag name = %q", CodeRelationshipsComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeRelationshipsComputeEnabled(func(key string) string {
			if key == CodeRelationshipsComputeEnvVar {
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
		if CodeRelationshipsComputeEnabled(only) {
			t.Errorf("%s must not enable the relationships lane", sibling)
		}
	}
	t.Setenv(CodeRelationshipsComputeEnvVar, "")
	if CodeRelationshipsComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeRelationshipsCensus is the static half of the zero-core
// claim for the ON lane.
func TestCodeRelationshipsCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/relationships", Handler: "Server.serveCodeRelationshipsLocal", Credential: "shared-key"},
	})
}

// TestCodeRelationshipsOnServesLocally pins the ON success path:
// byte parity with the directly mounted coreserve relationships
// handler in both negotiated shapes plus the v1 alias, one graph
// read per call, and no core contact. The canned row carries the
// full repo identity, so the 200 crosses hydration and enrichment
// untouched.
func TestCodeRelationshipsOnServesLocally(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipsGraphStub{row: codeRelationshipsGraphRow(), emitSpans: true}
	_, production, core, counter := codeRelationshipsServer(t, codeRelationshipsHandler(t, stub), nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{relationshipPath, ""},
		{relationshipPath, EnvelopeMIME},
		{"/api/v1/code/relationships", ""},
	} {
		want := codeRelationshipsReference(t, &codeRelationshipsGraphStub{row: codeRelationshipsGraphRow()}, codeRelationshipsCanonicalBody, tc.accept)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"entity_id":"e1"`) {
			t.Fatalf("reference answer = %d %q, want a 200 naming e1", want.Code, want.Body.String())
		}
		before := stub.singles.Load()
		rec := httptest.NewRecorder()
		production.ServeHTTP(rec, relationshipAuthedPost(tc.target, codeRelationshipsCanonicalBody, tc.accept))
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got := stub.singles.Load() - before; got != 1 {
			t.Errorf("%s: graph reads = %d, want 1", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "relationships ON success")

	slash := httptest.NewRecorder()
	production.ServeHTTP(slash, relationshipAuthedPost(relationshipPath+"/", codeRelationshipsCanonicalBody, ""))
	if slash.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404", slash.Code, slash.Body.String())
	}
}

// TestCodeRelationshipsOffRollbackRelaysByteForByte pins the OFF
// lane and the exact rollback: flag off relays core bytes, ON
// answers locally, off again restores the same bytes. The story
// sibling relays in every flag position (it is #391's lane).
func TestCodeRelationshipsOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipsGraphStub{row: codeRelationshipsGraphRow()}
	srv, production, core, counter := codeRelationshipsServer(t, codeRelationshipsHandler(t, stub), nil)
	srv.WithCodeRelationshipsCompute(false)

	off := httptest.NewRecorder()
	production.ServeHTTP(off, relationshipAuthedPost(relationshipPath, codeRelationshipsCanonicalBody, ""))
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || stub.singles.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, graph reads %d; want 1, 1, 0", core.hits, counter.Calls(), stub.singles.Load())
	}

	story := httptest.NewRecorder()
	production.ServeHTTP(story, relationshipAuthedPost(relationshipStoryPath, relationshipStoryBodies[0], ""))
	if story.Code != http.StatusOK || story.Body.String() != core.body {
		t.Fatalf("story ON-lane = %d %q, want the relayed core 200 (untouched by #390)", story.Code, story.Body.String())
	}

	srv.WithCodeRelationshipsCompute(true)
	on := httptest.NewRecorder()
	production.ServeHTTP(on, relationshipAuthedPost(relationshipPath, codeRelationshipsCanonicalBody, ""))
	if on.Code != http.StatusOK || core.hits != 2 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	storyOn := httptest.NewRecorder()
	production.ServeHTTP(storyOn, relationshipAuthedPost(relationshipStoryPath, relationshipStoryBodies[0], ""))
	if storyOn.Code != http.StatusOK || storyOn.Body.String() != core.body || core.hits != 3 {
		t.Errorf("story flag-ON = %d %q (core hits %d), want the relayed core 200", storyOn.Code, storyOn.Body.String(), core.hits)
	}

	srv.WithCodeRelationshipsCompute(false)
	back := httptest.NewRecorder()
	production.ServeHTTP(back, relationshipAuthedPost(relationshipPath, codeRelationshipsCanonicalBody, ""))
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 4 || stub.singles.Load() != 1 {
		t.Errorf("rollback = %d %q (core hits %d, graph reads %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, stub.singles.Load())
	}
}

// TestCodeRelationshipsOnUnknownEntityFailsClosed pins the
// no-graph/no-content answer order: with no graph row and no
// content store the lane answers core's unknown-entity 404 byte
// for byte with the direct mount, and zero core contact.
func TestCodeRelationshipsOnUnknownEntityFailsClosed(t *testing.T) {
	t.Parallel()

	for _, body := range []string{codeRelationshipsCanonicalBody, `{"name":"handleWire"}`} {
		stub := &codeRelationshipsGraphStub{}
		_, production, core, counter := codeRelationshipsServer(t, codeRelationshipsHandler(t, stub), nil)
		want := codeRelationshipsReference(t, &codeRelationshipsGraphStub{}, body, "")
		rec := httptest.NewRecorder()
		production.ServeHTTP(rec, relationshipAuthedPost(relationshipPath, body, ""))
		if rec.Code != http.StatusNotFound || rec.Body.String() != want.Body.String() {
			t.Errorf("body %q: %d %q, want core's 404 %q", body, rec.Code, rec.Body.String(), want.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("body %q: core hits = %d, want 0", body, core.hits)
		}
		counter.AssertZero(t, body)
	}
}

// TestCodeRelationshipsOnUnconfiguredFailsClosed pins the
// unconfigured shape: no handler answers the dest local 503 with
// zero core contact, never falling back to core (ADR-0002 binary
// ownership).
func TestCodeRelationshipsOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeRelationshipsServer(t, nil, nil)
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, relationshipAuthedPost(relationshipPath, codeRelationshipsCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}
}

// TestCodeRelationshipsProofRead is the P-READ proof for the lane:
// the shared-key ON success emits one neo4j/read span from the
// production graph path and every leg has zero core-origin calls.
func TestCodeRelationshipsProofRead(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipsGraphStub{row: codeRelationshipsGraphRow(), emitSpans: true}
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeRelationshipsCompute(true).
		WithCodeRelationshipsHandler(codeRelationshipsHandler(t, stub))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "relationships local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: relationshipPath, Credential: "valid", Body: codeRelationshipsCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "relationships denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: relationshipPath, Credential: "missing", Body: codeRelationshipsCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeRelationshipsBudgetExpiryAnswersRetryable503 pins the
// lane's own budget message: a library that returns without
// writing after the request budget expired gets the retryable 503
// carrying the relationships fixed message (not a sibling lane's),
// and files local_retryable_503.
func TestCodeRelationshipsBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeRelationshipsServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := relationshipAuthedPost(relationshipPath, codeRelationshipsCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeRelationshipsLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeRelationshipsBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the relationships budget message with reason timeout", body)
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

// TestCodeRelationshipsUnconfiguredMessageText pins the lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestCodeRelationshipsUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	_, production, _, _ := codeRelationshipsServer(t, nil, nil)
	rec := httptest.NewRecorder()
	production.ServeHTTP(rec, relationshipAuthedPost(relationshipPath, codeRelationshipsCanonicalBody, ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code relationships compute is not configured") {
		t.Errorf("no handler body = %q, want the relationships unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "cfg-summary compute is not configured") ||
		strings.Contains(rec.Body.String(), "taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeRelationshipsDenyBranch pins the family authorizer deny
// on the lane: the documented 403 with zero graph reads and zero
// core contact (reached only through the As seam today, as on the
// flow lanes).
func TestCodeRelationshipsDenyBranch(t *testing.T) {
	t.Parallel()

	stub := &codeRelationshipsGraphStub{row: codeRelationshipsGraphRow()}
	srv, _, core, _ := codeRelationshipsServer(t, codeRelationshipsHandler(t, stub), nil)
	rec := httptest.NewRecorder()
	srv.serveCodeRelationshipsLocalAs(rec, relationshipAuthedPost(relationshipPath, codeRelationshipsCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), relationshipFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if stub.singles.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: graph reads %d core hits %d, want 0 and 0", stub.singles.Load(), core.hits)
	}
}

// TestBuildCodeRelationshipsHandlerDefaultsBuilder pins the
// upstream fail-closed contract at the builder: deps without an
// explicit ContentRelationships still mount the non-nil production
// builder, and the mount registers ONLY the relationships route
// (the story sibling stays 404 on the same mux).
func TestBuildCodeRelationshipsHandlerDefaultsBuilder(t *testing.T) {
	t.Parallel()

	if coreserve.NewCodeContentRelationshipBuilder() == nil {
		t.Fatal("NewCodeContentRelationshipBuilder() = nil, want the non-nil production builder")
	}
	stub := &codeRelationshipsGraphStub{row: codeRelationshipsGraphRow()}
	handler, err := BuildCodeRelationshipsHandler(coreserve.GraphBackendNeo4j, coreserve.CodeRelationshipsDeps{
		Neo4j: stub,
	})
	if err != nil {
		t.Fatalf("BuildCodeRelationshipsHandler: %v", err)
	}
	rec := httptest.NewRecorder()
	req := relationshipAuthedPost(relationshipPath, codeRelationshipsCanonicalBody, "")
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("relationships status = %d, want 200 (builder must default, not fail closed)", rec.Code)
	}

	other := httptest.NewRecorder()
	handler.ServeHTTP(other, relationshipAuthedPost(relationshipStoryPath, relationshipStoryBodies[0], ""))
	if other.Code != http.StatusNotFound {
		t.Errorf("story status = %d, want 404 (builder mounts only #390, never #391)", other.Code)
	}
}
