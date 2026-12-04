// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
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

// bundlesCountingSource is a counting codeStoresSource.
type bundlesCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *bundlesCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// bootServeBundles runs one shared-key bundles POST through srv.
func bootServeBundles(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/bundles", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeBundlesComputeOffReadsOnlyTheFlag pins the dark
// default: with the flag off only the flag is read, the stores
// source is never called, and the call forwards to core.
func TestApplyCodeBundlesComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeBundlesComputeEnvVar: ""}}
	src := &bundlesCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeBundlesCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeBundlesComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeBundles(srv, `{"query":"wire"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeBundlesComputeWithMissingStoresServesLocal503 pins
// the half-configured lane: ON with a missing piece boots, logs
// one error naming the pieces, and answers the dest local 503
// without forwarding. A nil graph reader never mounts (upstream
// has no nil guard), so the handler slot stays empty.
func TestApplyCodeBundlesComputeWithMissingStoresServesLocal503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	var logs bytes.Buffer
	env := &recordingEnv{vars: map[string]string{api.CodeBundlesComputeEnvVar: "1"}}
	src := &bundlesCountingSource{stores: &codeStores{}, missing: []string{"code stores graph (verify)"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeBundlesCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("ON missing called source %d times, want 1", src.calls.Load())
	}
	if !strings.Contains(logs.String(), "code stores graph (verify)") {
		t.Errorf("ON missing logged %q, want the missing piece named", logs.String())
	}
	rec := bootServeBundles(srv, `{"query":"wire"}`)
	if rec.Code != http.StatusServiceUnavailable || hits != 0 {
		t.Errorf("ON missing = %d %q (core hits %d), want the local 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeBundlesComputeDegradedLogsDegraded pins the
// content-missing exception: ON with the graph verified but the
// content pool missing still wires the degraded handler (Content is
// inert on this route), logs degraded (not unconfigured) naming the
// piece, and answers from the wired library with no core contact.
func TestApplyCodeBundlesComputeDegradedLogsDegraded(t *testing.T) {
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
	env := &recordingEnv{vars: map[string]string{api.CodeBundlesComputeEnvVar: "1"}}
	src := &bundlesCountingSource{
		stores:  &codeStores{graph: graph},
		missing: []string{"content pool (ESHU_API_CODE_CONTENT_READ_DSN)"},
	}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeBundlesCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON degraded = %v", err)
	}
	if got := logs.String(); !strings.Contains(got, "degraded") || strings.Contains(got, "unconfigured") {
		t.Errorf("ON degraded logged %q, want degraded (not unconfigured) with the piece named", got)
	}
	if !strings.Contains(logs.String(), "content pool (ESHU_API_CODE_CONTENT_READ_DSN)") {
		t.Errorf("ON degraded logged %q, want the missing piece named", logs.String())
	}
	// The lazy graph dials an unreachable URI, so the attached
	// library answers its own graph error (not the unconfigured
	// lane 503): the request reached the wired handler with no
	// core contact.
	rec := bootServeBundles(srv, `{"query":"wire"}`)
	if strings.Contains(rec.Body.String(), "code bundles compute is not configured") {
		t.Errorf("ON degraded = %d %q, want the wired library answer, not the unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeBundlesComputeRefusesInvalidStores pins the boot
// refusal: a source error fails the boot with the lane named.
func TestApplyCodeBundlesComputeRefusesInvalidStores(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{api.CodeBundlesComputeEnvVar: "true"}}
	src := &bundlesCountingSource{err: errors.New("boom")}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeBundlesCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "code bundles compute") {
		t.Fatalf("ON error = %v, want the lane-named refusal", err)
	}
}

// TestCodeBundlesLaneHandlerNilGraphNeverMounts pins the
// bundles-critical posture: nil stores and nil graph readers
// return nil (the dest local 503), never a mount.
func TestCodeBundlesLaneHandlerNilGraphNeverMounts(t *testing.T) {
	t.Parallel()

	if h := codeBundlesLaneHandler(nil); h != nil {
		t.Error("nil stores: handler must be nil")
	}
	if h := codeBundlesLaneHandler(&codeStores{}); h != nil {
		t.Error("nil graph: handler must be nil")
	}
}

// TestApplyCodeBundlesComputeNilLogUsesDiscard pins the nil-logger
// branch: ON with a nil logger still refuses a broken source with
// the lane named instead of panicking.
func TestApplyCodeBundlesComputeNilLogUsesDiscard(t *testing.T) {
	t.Parallel()

	src := &bundlesCountingSource{err: errors.New("boom")}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeBundlesCompute(srv, bootEnv(map[string]string{api.CodeBundlesComputeEnvVar: "1"}), src.source, nil)
	if err == nil || !strings.Contains(err.Error(), "code bundles compute") {
		t.Fatalf("ON nil-log error = %v, want the lane-named refusal", err)
	}
}

// TestApplyCodeBundlesComputeOnWiresHandlerOverSharedStores pins the
// fully-configured lane: ON with the shared graph and content pool
// wires the coreserve mount. An empty-scope POST answers the
// library 400 before any graph read (never the unconfigured 503
// and never a forward) and the boot logs the wired line.
func TestApplyCodeBundlesComputeOnWiresHandlerOverSharedStores(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	db := sql.OpenDB(&structureInventoryScriptedDB{})
	t.Cleanup(func() { _ = db.Close() })
	var logs bytes.Buffer
	src := &bundlesCountingSource{
		handler: http.NewServeMux(),
		stores:  &codeStores{graph: openLazyCodeGraphForBoot(t), contentDB: db},
	}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeBundlesCompute(srv, bootEnv(map[string]string{api.CodeBundlesComputeEnvVar: "1"}), src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("ON called source %d times, want 1", src.calls.Load())
	}
	if !strings.Contains(logs.String(), "code bundles compute lane wired") {
		t.Errorf("ON logged %q, want the wired line", logs.String())
	}
	rec := bootServeBundles(srv, `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ON wired empty-scope POST = %d %q, want the library 400 (a 503 would mean the lane stayed unconfigured)", rec.Code, rec.Body.String())
	}
}
