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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

func graphEntitiesEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.GraphEntitiesComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

// TestApplyGraphEntitiesComputeOffReadsOnlyTheFlag pins the dark lane:
// OFF reads ESHU_API_GRAPH_ENTITIES_COMPUTE and nothing else, never
// touching the graph runtime or scoped-token chain.
func TestApplyGraphEntitiesComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	vars := graphEntitiesEnv(nil)
	vars[api.GraphEntitiesComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	graph := newGraphReadRuntime(&boot{}, env.get)
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyGraphEntitiesCompute(srv, env.get, "key", graph, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.GraphEntitiesComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("OFF asked the graph runtime; want no load and no open")
	}
}

// TestApplyGraphEntitiesComputeNoEnforcementStaysUnmounted pins that
// ON with no shared key and no scoped-token file builds no mux and
// opens no graph.
func TestApplyGraphEntitiesComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(graphEntitiesEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	if err := applyGraphEntitiesCompute(srv, get, "", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want one error naming the enforcement source", logs.String())
	}
	if graph.source != nil {
		t.Error("the graph opened with no enforcement source; want no open")
	}
}

// TestApplyGraphEntitiesComputeRefusesInvalidGraphConfig pins that an
// invalid graph config refuses boot cleanly under this flag without
// leaking the password.
func TestApplyGraphEntitiesComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()

	get := bootEnv(graphEntitiesEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	err := applyGraphEntitiesCompute(srv, get, "key", graph, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.GraphEntitiesComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want a refusal under %s without leaking password", err, api.GraphEntitiesComputeEnvVar)
	}
}

// TestApplyGraphEntitiesComputeRefusesBrokenScopedRegistry pins that a
// broken scoped-token registry refuses boot under this flag before any
// graph opens.
func TestApplyGraphEntitiesComputeRefusesBrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	badFile := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(badFile, []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("write bad registry: %v", err)
	}
	get := bootEnv(graphEntitiesEnv(map[string]string{scopedTokensFileEnv: badFile}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	err := applyGraphEntitiesCompute(srv, get, "key", graph, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.GraphEntitiesComputeEnvVar) {
		t.Fatalf("err = %v, want refusal under %s", err, api.GraphEntitiesComputeEnvVar)
	}
	if graph.source != nil {
		t.Error("graph opened despite broken scoped-token registry")
	}
}

// TestApplyGraphEntitiesComputeGraphAbsentBootsDegraded503 pins that ON
// with no graph opt-in boots degraded (graph_ready=false, library=false)
// and serves GET /api/v0/graph/entities with local 503 (never panics,
// never forwards to core).
func TestApplyGraphEntitiesComputeGraphAbsentBootsDegraded503(t *testing.T) {
	t.Parallel()

	core, coreHits := countingCore(t)
	get := bootEnv(map[string]string{api.GraphEntitiesComputeEnvVar: "1"})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	if err := applyGraphEntitiesCompute(srv, get, "key", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want degraded boot", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) || !strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want missing graph piece, graph_ready=false, library=false", logs.String())
	}
	if graph.source != nil {
		t.Error("graph source opened despite absent graph opt-in")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/graph/entities", nil)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("degraded GET = %d Retry-After=%q %q, want local 503 with no Retry-After", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
	if got := coreHits.Load(); got != 0 {
		t.Errorf("core hits = %d, want 0", got)
	}
}

// TestApplyGraphEntitiesComputeWiresGraphReadyZeroPG pins that ON with
// graph config opens ONLY the shared graph source (zero PG pools,
// single graph_read closer) and wires graph_ready=true, library=true.
func TestApplyGraphEntitiesComputeWiresGraphReadyZeroPG(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(graphEntitiesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyGraphEntitiesCompute(srv, get, "key", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if graph.source == nil {
		t.Fatal("shared graph source did not open")
	}
	t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"library":true`) {
		t.Errorf("logs = %s, want graph_ready=true and library=true", logs.String())
	}
	closers := b.closers()
	if len(closers) != 1 || closers[0].name != graphReadPoolCloser {
		t.Fatalf("closers = %+v, want exactly [%s] (zero PG pools)", closers, graphReadPoolCloser)
	}
}

// TestApplyGraphEntitiesComputeSharesGraphRuntime pins that when
// another lane (impact) already opened the shared graphReadRuntime,
// graph-entities reuses that exact source and registers no second
// driver or closer.
func TestApplyGraphEntitiesComputeSharesGraphRuntime(t *testing.T) {
	t.Parallel()

	b := &boot{}
	vars := graphEntitiesEnv(map[string]string{api.ImpactComputeEnvVar: "true"})
	get := bootEnv(vars)
	graph := newGraphReadRuntime(b, get)
	chains := &supplyChainChainSource{}
	srv := api.NewServer("http://core.invalid", "key")
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))

	if err := applyImpactCompute(srv, get, "key", graph, nil, chains, discard); err != nil {
		t.Fatalf("applyImpactCompute: %v", err)
	}
	firstSource := graph.source
	if firstSource == nil {
		t.Fatal("impact did not open shared graph source")
	}
	t.Cleanup(func() { _ = firstSource.Close(context.Background()) })

	if err := applyGraphEntitiesCompute(srv, get, "key", graph, chains, discard); err != nil {
		t.Fatalf("applyGraphEntitiesCompute: %v", err)
	}
	if graph.source != firstSource {
		t.Error("graph-entities opened a second graph source instead of sharing the runtime")
	}
	closers := b.closers()
	if len(closers) != 1 || closers[0].name != graphReadPoolCloser {
		t.Fatalf("closers = %+v, want exactly one %s closer", closers, graphReadPoolCloser)
	}
}
