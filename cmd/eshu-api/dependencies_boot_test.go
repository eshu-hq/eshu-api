// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

func dependenciesEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.DependenciesComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

// TestApplyDependenciesComputeOffReadsOnlyTheFlag pins the dark default:
// OFF reads only ESHU_API_DEPENDENCIES_COMPUTE, touches no graph runtime,
// and opens zero Postgres pools.
func TestApplyDependenciesComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	vars := dependenciesEnv(map[string]string{
		"ESHU_API_ADMIN_READ_DSN":  ":::bogus:::",
		"ESHU_API_IMPACT_READ_DSN": ":::bogus:::",
	})
	vars[api.DependenciesComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	b := &boot{}
	graph := newGraphReadRuntime(b, env.get)
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyDependenciesCompute(srv, env.get, "key", graph, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.DependenciesComputeEnvVar {
			t.Errorf("OFF read %q; only %s may be read", key, api.DependenciesComputeEnvVar)
		}
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("OFF asked the graph runtime; want no load and no open")
	}
	if len(b.closers()) != 0 {
		t.Errorf("OFF registered %d closers, want 0", len(b.closers()))
	}
}

// TestApplyDependenciesComputeNoEnforcementStaysUnmounted pins that ON
// with no shared key and no scoped-token file logs an error, opens no
// graph, and leaves the lane unmounted (local 503).
func TestApplyDependenciesComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(dependenciesEnv(nil))
	b := &boot{}
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	if err := applyDependenciesCompute(srv, get, "", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want boot with lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want error naming enforcement source", logs.String())
	}
	if graph.source != nil {
		t.Error("graph opened with no enforcement source; want no open")
	}
	if len(b.closers()) != 0 {
		t.Errorf("closers = %d, want 0", len(b.closers()))
	}
}

// TestApplyDependenciesComputeRefusesInvalidGraphConfig pins that an
// invalid graph config refuses boot cleanly under the dependencies flag
// without leaking the graph password.
func TestApplyDependenciesComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()

	get := bootEnv(dependenciesEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	err := applyDependenciesCompute(srv, get, "key", graph, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.DependenciesComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want refusal under %s without password", err, api.DependenciesComputeEnvVar)
	}
}

// TestApplyDependenciesComputeGraphAbsentBootsDegraded503 pins that ON
// with no graph opt-in boots cleanly, logs the missing graph piece and
// graph_ready=false, opens no graph, and answers local 503 for shared-key
// callers without ever touching core.
func TestApplyDependenciesComputeGraphAbsentBootsDegraded503(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.DependenciesComputeEnvVar: "1"})
	b := &boot{}
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "test-key")
	if err := applyDependenciesCompute(srv, get, "test-key", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want degraded boot", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) {
		t.Errorf("logs = %s, want missing %s and graph_ready=false", logs.String(), graphread.EnvURI)
	}
	if graph.source != nil {
		t.Error("graph source opened with no graph opt-in")
	}
	if len(b.closers()) != 0 {
		t.Errorf("closers = %d, want 0", len(b.closers()))
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/dependencies?limit=10", nil)
	req.Header.Set("Authorization", "Bearer test-key")
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "dependencies compute is not configured") {
		t.Fatalf("degraded serve = %d %q, want local not-configured 503", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != "" {
		t.Errorf("Retry-After = %q, want empty on unconfigured 503", rec.Header().Get("Retry-After"))
	}
}

// TestApplyDependenciesComputeOnOpensGraphOnlyZeroPG pins that ON opens
// only the shared graph source (one graph_read closer, zero PG pools or
// PG env reads) and wires graph_ready=true.
func TestApplyDependenciesComputeOnOpensGraphOnlyZeroPG(t *testing.T) {
	t.Parallel()

	vars := dependenciesEnv(map[string]string{
		"ESHU_API_ADMIN_READ_DSN":            ":::bogus:::",
		"ESHU_API_IMPACT_READ_DSN":           ":::bogus:::",
		"ESHU_API_PACKAGE_REGISTRY_READ_DSN": ":::bogus:::",
		"ESHU_API_CONTENT_READ_DSN":          ":::bogus:::",
	})
	env := &recordingEnv{vars: vars}
	b := &boot{}
	graph := newGraphReadRuntime(b, env.get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyDependenciesCompute(srv, env.get, "key", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if graph.source == nil {
		t.Fatal("shared graph source did not open")
	}
	t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
	if !strings.Contains(logs.String(), `"graph_ready":true`) {
		t.Errorf("logs = %s, want graph_ready=true", logs.String())
	}
	closers := b.closers()
	if len(closers) != 1 || closers[0].name != graphReadPoolCloser {
		t.Errorf("closers = %+v, want exactly one %q closer (zero PG pools)", closers, graphReadPoolCloser)
	}
	for key := range env.keys() {
		if strings.HasSuffix(key, "_DSN") {
			t.Errorf("dependencies lane read PG DSN key %q; must stay Neo4j-only (zero PG)", key)
		}
	}
}

// TestApplyDependenciesComputeReusesSharedGraphRuntime pins that when an
// earlier ON lane already opened graphReadRuntime, dependencies reuses
// the same *graphread.Source and registers no second closer.
func TestApplyDependenciesComputeReusesSharedGraphRuntime(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(dependenciesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	first, err := graph.open()
	if err != nil || first == nil {
		t.Fatalf("pre-open graph: src=%v err=%v", first, err)
	}
	t.Cleanup(func() { _ = first.Close(context.Background()) })

	srv := api.NewServer("http://core.invalid", "key")
	if err := applyDependenciesCompute(srv, get, "key", graph, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("applyDependenciesCompute: %v", err)
	}
	if graph.source != first {
		t.Error("applyDependenciesCompute opened a second graph source instead of reusing shared runtime")
	}
	if len(b.closers()) != 1 {
		t.Errorf("closers = %d, want 1 shared graph_read closer", len(b.closers()))
	}
}
