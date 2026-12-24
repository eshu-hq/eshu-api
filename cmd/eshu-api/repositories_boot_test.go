// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/repositoriesread"
)

// repositoriesEnv is graphEnv with a repositories reader DSN set.
func repositoriesEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	if _, ok := vars[repositoriesread.DSNEnv]; !ok {
		vars[repositoriesread.DSNEnv] = "postgres://repositories_read:pw@127.0.0.1:1/eshu?sslmode=disable"
	}
	return vars
}

// TestApplyRepositoriesComputeAbsentConfigReadsOnlyPresenceKeys pins
// the presence gate: with neither graph URI nor repositories DSN set,
// boot reads only those keys and never opens graph or reader sources.
func TestApplyRepositoriesComputeAbsentConfigReadsOnlyPresenceKeys(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{
		graphread.EnvURI:        "",
		repositoriesread.DSNEnv: "",
	}}
	graph := newGraphReadRuntime(&boot{}, env.get)
	readerCalls := 0
	source := func() (*repositoriesReader, []string, error) {
		readerCalls++
		return nil, nil, nil
	}
	srv := api.NewServer("key")
	if err := applyRepositoriesCompute(srv, env.get, "key", graph, source, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("absent config: err = %v", err)
	}
	seen := env.keys()
	for key := range seen {
		if key != graphread.EnvURI && key != repositoriesread.DSNEnv {
			t.Errorf("absent config read %q; only %s and %s may be read", key, graphread.EnvURI, repositoriesread.DSNEnv)
		}
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("absent config asked the graph runtime; want no load and no open")
	}
	if readerCalls != 0 {
		t.Errorf("absent config asked the reader source %d times; want 0", readerCalls)
	}
}

// TestApplyRepositoriesComputeNoEnforcementStaysUnmounted pins that
// ON with no shared key and no scoped-token file builds no mux and
// opens no graph (an unenforced mux would answer anonymously).
func TestApplyRepositoriesComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("")
	if err := applyRepositoriesCompute(srv, get, "", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want one error naming the enforcement source", logs.String())
	}
	if graph.source != nil {
		t.Error("the graph opened with no enforcement source; want no open")
	}
}

// TestApplyRepositoriesComputeRefusesInvalidGraphConfig pins that
// an invalid graph config refuses the boot under the repositories
// flag.
func TestApplyRepositoriesComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()

	get := bootEnv(repositoriesEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("key")
	err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "repositories compute") || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want a refusal for repositories compute without the password", err)
	}
}

// TestApplyRepositoriesComputeGraphAbsentBootsNotReady pins the
// missing-graph path: DSN present with no graph opt-in boots, logs the
// missing piece, and wires the lane not-ready.
func TestApplyRepositoriesComputeGraphAbsentBootsNotReady(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{repositoriesread.DSNEnv: "postgres://repositories_read:pw@127.0.0.1:1/eshu?sslmode=disable"})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	if err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane not-ready", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) {
		t.Errorf("logs = %s, want the missing graph piece and graph_ready=false", logs.String())
	}
	if graph.source != nil {
		t.Error("a source opened with no graph opt-in")
	}
}

// TestApplyRepositoriesComputeWiresGraphReady pins the configured
// path: the shared source opens once (lazy dial) and the lane
// wires graph-ready; with no reader source the PG legs stay
// unready (db_ready=false).
func TestApplyRepositoriesComputeWiresGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	if err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if graph.source == nil {
		t.Fatal("the shared source did not open")
	}
	t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) {
		t.Errorf("logs = %s, want graph_ready=true and db_ready=false (no reader source in this build shape)", logs.String())
	}
}

// TestApplyRepositoriesComputeWiresDBReadyFromReader pins that a
// probed repositories reader lends its own pool to the mux
// (db_ready=true), and a missing piece leaves the PG legs
// unready (db_ready=false) without darkening graph readiness.
// The OFF lane never asks the reader source.
func TestApplyRepositoriesComputeWiresDBReadyFromReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	b := &boot{}
	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	ready := (&countingRepositoriesSource{reader: &repositoriesReader{DB: pool}}).source
	if err := applyRepositoriesCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) {
		t.Errorf("logs = %s, want graph_ready=true and db_ready=true", logs.String())
	}
}

// TestApplyRepositoriesComputeReaderMissingKeepsGraphReady pins the
// split: a missing reader (no DSN, failed probe) logs one error
// line and wires db_ready=false while the graph routes still
// serve (graph_ready=true).
func TestApplyRepositoriesComputeReaderMissingKeepsGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	missing := (&countingRepositoriesSource{missing: []string{"reader pool (ESHU_API_REPOSITORIES_READ_DSN)"}}).source
	if err := applyRepositoriesCompute(srv, get, "key", graph, missing, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the PG legs unconfigured", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) ||
		!strings.Contains(logs.String(), "ESHU_API_REPOSITORIES_READ_DSN") {
		t.Errorf("logs = %s, want graph_ready=true, db_ready=false, and the missing DSN", logs.String())
	}
}

// TestApplyRepositoriesComputeReaderErrorRefusesBoot pins that an
// invalid reader configuration (a source error) refuses the
// boot under the repositories flag.
func TestApplyRepositoriesComputeReaderErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("key")
	broken := (&countingRepositoriesSource{err: errRepositoriesSeamBoom}).source
	err := applyRepositoriesCompute(srv, get, "key", graph, broken, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "repositories compute") {
		t.Fatalf("err = %v, want a refusal for repositories compute", err)
	}
}

// TestApplyRepositoriesComputeWiresCatalogAndRepositories pins that one
// shared graph source and one shared reader pool wire both
// /api/v0/catalog and /api/v0/repositories locally.
func TestApplyRepositoriesComputeWiresCatalogAndRepositories(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	b := &boot{}
	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	ready := (&countingRepositoriesSource{reader: &repositoriesReader{DB: pool}}).source
	if err := applyRepositoriesCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"lane":"repositories"`) || !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) {
		t.Errorf("logs = %s, want lane=repositories and both stores ready", logs.String())
	}

	for _, target := range []string{"/api/v0/catalog", "/api/v0/repositories"} {
		rec := bootServeSupply(srv, "key", target)
		body := rec.Body.String()
		if strings.Contains(body, "not configured") || rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, "graph temporarily unavailable") {
			t.Fatalf("GET %s = %d body=%q; want wired coreserve mux graph-unavailable 503 (not seam not-configured 503)", target, rec.Code, body)
		}
	}
}
