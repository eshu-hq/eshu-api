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
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// bootServeQualityInspect runs one shared-key quality-inspect POST through srv.
func bootServeQualityInspect(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/quality/inspect", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// qualityInspectBoodBadBody is rejected by core's library before any
// store touch, so the wired lane answers it without a backend.
const qualityInspectBootBadBody = `{"check":`

// TestApplyCodeQualityInspectComputeOffReadsOnlyTheFlag pins the
// dark default: with the flag off only the flag is read, the stores
// runtime is never touched, and the call forwards to core. A sibling
// lane flag being on must not enable this lane.
func TestApplyCodeQualityInspectComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeQualityInspectComputeEnvVar: "",
		api.CodeFlowTaintPathComputeEnvVar:  "true",
	}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeQualityInspectCompute(srv, env.get, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeQualityInspectComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeQualityInspect(srv, `{"repo_id":"r1"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 {
		t.Errorf("OFF = %d %q (core hits %d), want the core forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeQualityInspectComputeOnWithoutStoresBoots pins the
// no-source degrade: flag ON with no stores runtime in the build
// boots, logs one error naming the missing piece, and answers the
// lane's own unconfigured 503 without forwarding.
func TestApplyCodeQualityInspectComputeOnWithoutStoresBoots(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeQualityInspectCompute(srv, bootEnv(map[string]string{api.CodeQualityInspectComputeEnvVar: "true"}), nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), "no source in this build") {
		t.Errorf("logs = %s, want one error naming the missing source", logs.String())
	}
	rec := bootServeQualityInspect(srv, `{"check":"function_length","repo_id":"repo-1"}`)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no source = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code quality-inspect compute is not configured") {
		t.Errorf("no source body = %q, want the quality-inspect unconfigured message", rec.Body.String())
	}
}

// TestApplyCodeQualityInspectComputeRefusesOnSourceError pins the
// boot refusal of an invalid stores configuration: the source error
// propagates naming the flag, and the nil logger keeps its discard
// branch covered.
func TestApplyCodeQualityInspectComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid code stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	rt := &codeStoresRuntime{built: true, err: boom}
	err := applyCodeQualityInspectCompute(srv, bootEnv(map[string]string{api.CodeQualityInspectComputeEnvVar: "1"}), rt, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeQualityInspectComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}

// TestApplyCodeQualityInspectComputeWithNilStoresDegrades pins the
// source-returned-none leg: the stores answer nothing, the boot
// logs the missing piece, and the lane answers the unconfigured
// 503 without forwarding.
func TestApplyCodeQualityInspectComputeWithNilStoresDegrades(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	rt := &codeStoresRuntime{built: true}
	if err := applyCodeQualityInspectCompute(srv, bootEnv(map[string]string{api.CodeQualityInspectComputeEnvVar: "1"}), rt, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), "source returned none") {
		t.Errorf("logs = %s, want one error naming the missing stores", logs.String())
	}
	rec := bootServeQualityInspect(srv, `{"check":"function_length","repo_id":"repo-1"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code quality-inspect compute is not configured") {
		t.Errorf("nil stores = %d %q, want the unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeQualityInspectComputeWithNilGraphDegrades pins the
// nil-graph refusal: the stores carry no graph handle, the builder
// refuses the mount, and the lane answers the unconfigured 503
// without forwarding.
func TestApplyCodeQualityInspectComputeWithNilGraphDegrades(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	rt := &codeStoresRuntime{built: true, handler: http.NewServeMux(), stores: &codeStores{}}
	if err := applyCodeQualityInspectCompute(srv, bootEnv(map[string]string{api.CodeQualityInspectComputeEnvVar: "true"}), rt, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), "mount returned none") {
		t.Errorf("logs = %s, want one error naming the refused mount", logs.String())
	}
	rec := bootServeQualityInspect(srv, `{"check":"function_length","repo_id":"repo-1"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code quality-inspect compute is not configured") {
		t.Errorf("nil graph = %d %q, want the unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeQualityInspectComputeWiresHandler pins the wired
// lane: ON with the shared stores mounts core's quality-inspect
// route over the lazy graph handle (opened from env only, never
// dialed) and answers locally — core's own 400 for malformed JSON,
// which the library rejects before any store touch — with zero core
// contact.
func TestApplyCodeQualityInspectComputeWiresHandler(t *testing.T) {
	t.Parallel()

	graph, err := coreserve.OpenCodeGraph(context.Background(), bootEnv(map[string]string{
		"ESHU_GRAPH_BACKEND":  "neo4j",
		"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
		"ESHU_NEO4J_USERNAME": "reader",
		"ESHU_NEO4J_PASSWORD": "pw",
	}), slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatalf("open code graph: %v", err)
	}
	t.Cleanup(func() { _ = graph.Close(context.Background()) })
	if graph.Reader() == nil {
		t.Fatal("graph reader = nil, want the lazy executor for the mount")
	}
	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	rt := &codeStoresRuntime{built: true, handler: http.NewServeMux(), stores: &codeStores{graph: graph}}
	if err := applyCodeQualityInspectCompute(srv, bootEnv(map[string]string{api.CodeQualityInspectComputeEnvVar: "1"}), rt, nil); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	rec := bootServeQualityInspect(srv, qualityInspectBootBadBody)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("wired = %d %q, want core's local 400 with no forward", rec.Code, rec.Body.String())
	}
}
