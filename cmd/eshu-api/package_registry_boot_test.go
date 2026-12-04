// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// packageRegistryEnv is graphEnv with the package-registry flag on instead
// of the delta flag.
func packageRegistryEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.PackageRegistryComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

// TestApplyPackageRegistryComputeOffReadsOnlyTheFlag pins the dark
// lane: OFF reads the flag and nothing else, and never asks the
// graph.
func TestApplyPackageRegistryComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	vars := packageRegistryEnv(nil)
	vars[api.PackageRegistryComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	graph := newGraphReadRuntime(&boot{}, env.get)
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyPackageRegistryCompute(srv, env.get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.PackageRegistryComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("OFF asked the graph runtime; want no load and no open")
	}
}

// TestApplyPackageRegistryComputeNoEnforcementStaysUnmounted pins that
// ON with no shared key and no scoped-token file builds no mux and
// opens no graph (an unenforced mux would answer anonymously).
func TestApplyPackageRegistryComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(packageRegistryEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	if err := applyPackageRegistryCompute(srv, get, "", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want one error naming the enforcement source", logs.String())
	}
	if graph.source != nil {
		t.Error("the graph opened with no enforcement source; want no open")
	}
}

// TestApplyPackageRegistryComputeRefusesInvalidGraphConfig pins that
// an invalid graph config refuses the boot under the package-registry
// flag.
func TestApplyPackageRegistryComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()

	get := bootEnv(packageRegistryEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	err := applyPackageRegistryCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.PackageRegistryComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want a refusal under the package-registry flag without the password", err)
	}
}

// TestApplyPackageRegistryComputeGraphAbsentBootsNotReady pins the
// missing-graph path: ON with no graph opt-in boots, logs the
// missing piece, and wires the lane not-ready (a flipped route
// would answer the local 503, proven in the api matrix).
func TestApplyPackageRegistryComputeGraphAbsentBootsNotReady(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.PackageRegistryComputeEnvVar: "1"})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyPackageRegistryCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane not-ready", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) ||
		!strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want the missing graph piece, graph_ready=false, and no library mux", logs.String())
	}
	if graph.source != nil {
		t.Error("a source opened with no graph opt-in")
	}
}

// TestApplyPackageRegistryComputeWiresGraphReady pins the configured
// path: the shared source opens once (lazy dial) and the lane
// wires graph-ready; with no reader source the PG legs stay
// unready (db_ready=false) and no mux is built.
func TestApplyPackageRegistryComputeWiresGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(packageRegistryEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyPackageRegistryCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if graph.source == nil {
		t.Fatal("the shared source did not open")
	}
	t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) ||
		!strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want graph_ready=true, db_ready=false, and no library mux (no reader source in this build shape)", logs.String())
	}
}

// TestApplyPackageRegistryComputeWiresDBReadyFromReader pins that a
// probed package-registry reader lends its own pool to the mux
// (db_ready=true, library built), and a missing piece leaves the PG
// legs unready (db_ready=false) without darkening graph readiness,
// and builds no mux.
// The OFF lane never asks the reader source.
func TestApplyPackageRegistryComputeWiresDBReadyFromReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	b := &boot{}
	get := bootEnv(packageRegistryEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	ready := (&countingPackageRegistrySource{reader: &packageRegistryReader{DB: pool}}).source
	if err := applyPackageRegistryCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) ||
		!strings.Contains(logs.String(), `"library":true`) {
		t.Errorf("logs = %s, want graph_ready=true, db_ready=true, and the library mux built", logs.String())
	}
}

// TestApplyPackageRegistryComputeReaderMissingKeepsGraphReady pins the
// split: a missing reader (no DSN, failed probe) logs one error
// line and wires db_ready=false while the graph routes still
// serve (graph_ready=true).
func TestApplyPackageRegistryComputeReaderMissingKeepsGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(packageRegistryEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	missing := (&countingPackageRegistrySource{missing: []string{"reader pool (ESHU_API_PACKAGE_REGISTRY_READ_DSN)"}}).source
	if err := applyPackageRegistryCompute(srv, get, "key", graph, missing, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the PG legs unconfigured", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) ||
		!strings.Contains(logs.String(), `"library":false`) || !strings.Contains(logs.String(), "ESHU_API_PACKAGE_REGISTRY_READ_DSN") {
		t.Errorf("logs = %s, want graph_ready=true, db_ready=false, no library mux, and the missing DSN", logs.String())
	}
}

// TestApplyPackageRegistryComputeReaderErrorRefusesBoot pins that an
// invalid reader configuration (a source error) refuses the
// boot under the package-registry flag.
func TestApplyPackageRegistryComputeReaderErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	get := bootEnv(packageRegistryEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	broken := (&countingPackageRegistrySource{err: errPackageRegistrySeamBoom}).source
	err := applyPackageRegistryCompute(srv, get, "key", graph, broken, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.PackageRegistryComputeEnvVar) {
		t.Fatalf("err = %v, want a refusal under the package-registry flag", err)
	}
}

// TestApplyPackageRegistryComputeOffNeverAsksSource pins that OFF
// never calls the reader source (no pool, no probe).
func TestApplyPackageRegistryComputeOffNeverAsksSource(t *testing.T) {
	t.Parallel()

	vars := packageRegistryEnv(nil)
	vars[api.PackageRegistryComputeEnvVar] = ""
	graph := newGraphReadRuntime(&boot{}, bootEnv(vars))
	src := &countingPackageRegistrySource{reader: &packageRegistryReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyPackageRegistryCompute(srv, bootEnv(vars), "key", graph, src.source, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	if src.calls != 0 {
		t.Errorf("OFF asked the reader source %d times; want 0", src.calls)
	}
}

// TestBuildPackageRegistryMuxRefusesNilDependencies pins that the
// builder never hands the library a mux over a nil graph or nil
// pool.
func TestBuildPackageRegistryMuxRefusesNilDependencies(t *testing.T) {
	t.Parallel()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := buildPackageRegistryMuxForFlag(nil, bootEnv(nil), "key", nil, nil, nil, log, "flag"); err == nil ||
		!strings.Contains(err.Error(), "needs both the graph source and the reader pool") {
		t.Fatalf("err = %v, want a refusal naming both dependencies", err)
	}
	if _, err := buildPackageRegistryMuxForFlag(nil, bootEnv(nil), "key", statusFakePool(t, 2), nil, nil, log, "flag"); err == nil {
		t.Fatal("a nil graph must refuse the build")
	}
}
