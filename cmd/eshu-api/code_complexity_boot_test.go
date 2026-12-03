// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// complexityCountingSource is a counting codeStoresSource.
type complexityCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *complexityCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// bootServeComplexity runs one shared-key complexity POST through srv.
func bootServeComplexity(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/complexity", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeComplexityComputeOffReadsOnlyTheFlag pins the dark
// default: with the flag off only the flag is read, the stores
// source is never called, and the call forwards to core.
func TestApplyCodeComplexityComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeScanComplexityComputeEnvVar: ""}}
	src := &complexityCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeComplexityCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeScanComplexityComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeComplexity(srv, `{"repo_id":"repo-1","limit":2}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeComplexityComputeWithMissingStoresServesLocal503 pins
// the half-configured lane: ON with a missing piece boots, logs
// one error naming the pieces, and answers the dest local 503
// without forwarding. A nil graph reader never mounts (upstream
// has no nil guard), so the handler slot stays empty.
func TestApplyCodeComplexityComputeWithMissingStoresServesLocal503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	var logs bytes.Buffer
	env := &recordingEnv{vars: map[string]string{api.CodeScanComplexityComputeEnvVar: "1"}}
	src := &complexityCountingSource{stores: &codeStores{}, missing: []string{"code stores graph (verify)"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeComplexityCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("ON missing called source %d times, want 1", src.calls.Load())
	}
	if !strings.Contains(logs.String(), "code stores graph (verify)") {
		t.Errorf("ON missing logged %q, want the missing piece named", logs.String())
	}
	rec := bootServeComplexity(srv, `{"repo_id":"repo-1","limit":2}`)
	if rec.Code != http.StatusServiceUnavailable || hits != 0 {
		t.Errorf("ON missing = %d %q (core hits %d), want the local 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeComplexityComputeDegradedLogsDegraded pins the
// content-missing exception: ON with the graph verified but the
// content pool missing still wires the degraded (selector-only)
// handler, logs degraded (not unconfigured) naming the piece, and
// answers from the wired library with no core contact.
func TestApplyCodeComplexityComputeDegradedLogsDegraded(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	graph, err := coreserve.OpenCodeGraph(context.Background(), bootEnv(map[string]string{
		"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
		"ESHU_NEO4J_USERNAME": "reader",
		"ESHU_NEO4J_PASSWORD": "pw",
	}), slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatalf("OpenCodeGraph: %v", err)
	}
	t.Cleanup(func() { _ = graph.Close(context.Background()) })
	if graph.Reader() == nil {
		t.Fatal("Reader() = nil, want the shared executor")
	}
	var logs bytes.Buffer
	env := &recordingEnv{vars: map[string]string{api.CodeScanComplexityComputeEnvVar: "1"}}
	src := &complexityCountingSource{
		stores:  &codeStores{graph: graph},
		missing: []string{"content pool (ESHU_API_CODE_CONTENT_READ_DSN)"},
	}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeComplexityCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON degraded = %v", err)
	}
	if got := logs.String(); !strings.Contains(got, "degraded") || strings.Contains(got, "unconfigured") {
		t.Errorf("ON degraded logged %q, want degraded (not unconfigured) with the piece named", got)
	}
	if !strings.Contains(logs.String(), "content pool (ESHU_API_CODE_CONTENT_READ_DSN)") {
		t.Errorf("ON degraded logged %q, want the missing piece named", logs.String())
	}
	// The lazy graph dials an unreachable URI, so the attached
	// library answers its own graph 503 (not the unconfigured
	// lane 503): the request reached the wired handler with no
	// core contact. The api suite pins the degraded 200 with a
	// fake graph; here the boot wiring is the claim.
	rec := bootServeComplexity(srv, `{"repo_id":"repo-1","limit":2}`)
	if strings.Contains(rec.Body.String(), "code complexity compute is not configured") {
		t.Errorf("ON degraded = %d %q, want the wired library answer, not the unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeComplexityComputeRefusesInvalidStores pins the boot
// refusal: a source error fails the boot with the lane named.
func TestApplyCodeComplexityComputeRefusesInvalidStores(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{api.CodeScanComplexityComputeEnvVar: "true"}}
	src := &complexityCountingSource{err: errors.New("boom")}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeComplexityCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "code complexity compute") {
		t.Fatalf("ON error = %v, want the lane-named refusal", err)
	}
}

// TestCodeComplexityLaneHandlerNilGraphNeverMounts pins the
// complexity-critical posture: nil stores and nil graph readers
// return nil (the dest local 503), never a mount.
func TestCodeComplexityLaneHandlerNilGraphNeverMounts(t *testing.T) {
	t.Parallel()

	if h := codeComplexityLaneHandler(nil); h != nil {
		t.Error("nil stores: handler must be nil")
	}
	if h := codeComplexityLaneHandler(&codeStores{}); h != nil {
		t.Error("nil graph: handler must be nil")
	}
}

// TestMountCodeComplexityNilMuxContract pins the pinned-coreserve
// (v0.8.0) mount error contract both complexity builds rely on
// when discarding the mount error: MountCodeComplexity fails only
// on a nil mux (core internal/query/codequery/code_graph_scan_mount.go)
// and mounts over the exact deps shape the builds pass (lazy graph
// reader plus content reader). A future library dep-validation
// error fails here at bump time instead of silently serving an
// empty mux in production.
func TestMountCodeComplexityNilMuxContract(t *testing.T) {
	t.Parallel()

	deps := coreserve.CodeGraphScanDeps{Neo4j: openLazyCodeGraphForBoot(t).Reader()}
	if err := coreserve.MountCodeComplexity(nil, deps); err == nil {
		t.Fatal("MountCodeComplexity(nil, deps) = nil, want the nil-mux error")
	}
	if err := coreserve.MountCodeComplexity(http.NewServeMux(), deps); err != nil {
		t.Fatalf("MountCodeComplexity(fresh mux, build deps) = %v, want nil", err)
	}
}

// TestCodeComplexityLaneHandlerMountsOverContentPool pins the
// content-present leg: a nil content pool mounts degraded, but a
// pool handle mounts the full lane. The pool never dials (the
// shared unopened handle) and the lazy graph never dials the
// unreachable URI, so the test is hermetic.
func TestCodeComplexityLaneHandlerMountsOverContentPool(t *testing.T) {
	t.Parallel()

	h := codeComplexityLaneHandler(&codeStores{graph: openLazyCodeGraphForBoot(t), contentDB: unopenedContentDB()})
	if h == nil {
		t.Fatal("stores with graph and content pool: handler must be non-nil")
	}
}

// TestApplyCodeComplexityComputeWiresHandler pins the wired lane:
// ON with the stores attaches the mount over the lazy graph
// reader, and the slash twin answers the library mux's 404
// without touching the graph or the core. The graph opens lazy
// against an unreachable URI, so no backend is dialed; the
// nil-logger leg pins the discard fallback. Content stays nil,
// so the mount serves degraded (selector-only).
func TestApplyCodeComplexityComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	graph, err := coreserve.OpenCodeGraph(context.Background(), bootEnv(map[string]string{
		"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
		"ESHU_NEO4J_USERNAME": "reader",
		"ESHU_NEO4J_PASSWORD": "pw",
	}), slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatalf("OpenCodeGraph: %v", err)
	}
	t.Cleanup(func() { _ = graph.Close(context.Background()) })
	if graph.Reader() == nil {
		t.Fatal("Reader() = nil, want the shared executor")
	}
	srv := api.NewServer(core.URL, "key")
	src := &complexityCountingSource{handler: http.NewServeMux(), stores: &codeStores{graph: graph}}
	if err := applyCodeComplexityCompute(srv, bootEnv(map[string]string{api.CodeScanComplexityComputeEnvVar: "1"}), src.source, nil); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("source calls = %d, want 1", src.calls.Load())
	}
	slash := httptest.NewRequest(http.MethodPost, "/api/v0/code/complexity/", nil)
	slash.Header.Set("Authorization", "Bearer key")
	slash.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, slash)
	if rec.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404 with no graph or core contact", rec.Code, rec.Body.String())
	}
}
