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
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// impactEnv is graphEnv with the impact flag on instead of the
// delta flag.
func impactEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.ImpactComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

// TestApplyImpactComputeOffReadsOnlyTheFlag pins the dark lane:
// OFF reads the flag and nothing else, and never asks the graph.
func TestApplyImpactComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	vars := impactEnv(nil)
	vars[api.ImpactComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	graph := newGraphReadRuntime(&boot{}, env.get)
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyImpactCompute(srv, env.get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.ImpactComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("OFF asked the graph runtime; want no load and no open")
	}
}

// TestApplyImpactComputeNoEnforcementStaysUnmounted pins that ON
// with no shared key and no scoped-token file builds no mux and
// opens no graph (an unenforced mux would answer anonymously).
func TestApplyImpactComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(impactEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	if err := applyImpactCompute(srv, get, "", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want one error naming the enforcement source", logs.String())
	}
	if graph.source != nil {
		t.Error("the graph opened with no enforcement source; want no open")
	}
}

// TestApplyImpactComputeRefusesInvalidGraphConfig pins that an
// invalid graph config refuses the boot under the impact flag.
func TestApplyImpactComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()

	get := bootEnv(impactEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	err := applyImpactCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.ImpactComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want a refusal under the impact flag without the password", err)
	}
}

// TestApplyImpactComputeGraphAbsentBootsNotReady pins the
// missing-graph path: ON with no graph opt-in boots, logs the
// missing piece, and wires the lane not-ready (the flipped route
// answers the local 503, proven in the api matrix).
func TestApplyImpactComputeGraphAbsentBootsNotReady(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.ImpactComputeEnvVar: "1"})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyImpactCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane not-ready", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) {
		t.Errorf("logs = %s, want the missing graph piece and graph_ready=false", logs.String())
	}
	if graph.source != nil {
		t.Error("a source opened with no graph opt-in")
	}
}

// TestApplyImpactComputeWiresGraphReady pins the configured
// path: the shared source opens once (lazy dial) and the lane
// wires graph-ready; with no reader source the PG legs stay
// unready (db_ready=false).
func TestApplyImpactComputeWiresGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(impactEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyImpactCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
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

// TestApplyImpactComputeWiresDBReadyFromReader pins ruling Q2.4:
// a probed impact reader lends its own pool to the mux
// (db_ready=true), and a missing piece leaves the PG legs
// unready (db_ready=false) without darkening graph readiness.
// The OFF lane never asks the reader source.
func TestApplyImpactComputeWiresDBReadyFromReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	b := &boot{}
	get := bootEnv(impactEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	ready := (&countingImpactSource{reader: &impactReader{DB: pool}}).source
	if err := applyImpactCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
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

// TestApplyImpactComputeReaderMissingKeepsGraphReady pins the
// split: a missing reader (no DSN, failed probe) logs one error
// line and wires db_ready=false while the graph-only routes
// still serve (graph_ready=true).
func TestApplyImpactComputeReaderMissingKeepsGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(impactEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	missing := (&countingImpactSource{missing: []string{"reader pool (ESHU_API_IMPACT_READ_DSN)"}}).source
	if err := applyImpactCompute(srv, get, "key", graph, missing, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the PG legs unconfigured", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) ||
		!strings.Contains(logs.String(), "ESHU_API_IMPACT_READ_DSN") {
		t.Errorf("logs = %s, want graph_ready=true, db_ready=false, and the missing DSN", logs.String())
	}
}

// TestApplyImpactComputeReaderErrorRefusesBoot pins that an
// invalid reader configuration (a source error) refuses the
// boot under the impact flag.
func TestApplyImpactComputeReaderErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	get := bootEnv(impactEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	broken := (&countingImpactSource{err: errImpactSeamBoom}).source
	err := applyImpactCompute(srv, get, "key", graph, broken, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.ImpactComputeEnvVar) {
		t.Fatalf("err = %v, want a refusal under the impact flag", err)
	}
}

// graphReadClosers counts the graph_read closers registered on b.
func graphReadClosers(b *boot) int {
	n := 0
	for _, pool := range b.pools {
		if pool.name == graphReadPoolCloser {
			n++
		}
	}
	return n
}

// TestImpactBootMatrixSharedGraph is Required proof 5, composed
// at the apply-step level: impact ON x {delta ON, OFF} x {graph
// configured, absent, invalid}. The reader ready/not axis is
// pinned by TestApplyImpactComputeWiresDBReadyFromReader,
// TestApplyImpactComputeReaderMissingKeepsGraphReady, and
// TestApplyImpactComputeWiresGraphReady (db_ready true/false,
// graph readiness unaffected). Invariants: an invalid graph
// config refuses under the first ON lane to ask; absent config
// boots both lanes unconfigured; configured opens exactly one
// shared source with exactly one graph_read closer whichever
// lane asked first.
func TestImpactBootMatrixSharedGraph(t *testing.T) {
	t.Parallel()

	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	deltaReady := func() deltaUnionReadSource {
		return fakeDeltaSource(nil, adminread.NewStoreFromPool(emptyDeltaPool{}), 3, nil, nil)
	}
	deltaMissing := func() deltaUnionReadSource {
		return fakeDeltaSource(nil, nil, 0, []string{"reader pool (ESHU_API_DELTA_UNION_READ_DSN)"}, nil)
	}

	run := func(t *testing.T, vars map[string]string, deltaOn bool, deltaSource deltaUnionReadSource) (*boot, *graphReadRuntime, error, error) {
		t.Helper()
		b := &boot{}
		get := bootEnv(vars)
		graph := newGraphReadRuntime(b, get)
		srv := api.NewServer("http://core.invalid", "key")
		var deltaErr error
		if deltaOn {
			deltaErr = applyDeltaUnionCompute(srv, get, deltaSource, graph, discard)
			if deltaErr != nil {
				return b, graph, deltaErr, nil
			}
		}
		impactErr := applyImpactCompute(srv, get, "key", graph, nil, nil, discard)
		return b, graph, deltaErr, impactErr
	}
	bothOn := func(extra map[string]string) map[string]string {
		vars := graphEnv(extra)
		vars[api.ImpactComputeEnvVar] = "true"
		return vars
	}

	t.Run("both on, configured: one source, one closer", func(t *testing.T) {
		t.Parallel()
		b, graph, deltaErr, impactErr := run(t, bothOn(nil), true, deltaReady())
		if deltaErr != nil || impactErr != nil {
			t.Fatalf("delta=%v impact=%v", deltaErr, impactErr)
		}
		t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
		if graph.source == nil || graphReadClosers(b) != 1 {
			t.Fatalf("source=%v closers=%d, want one shared source and closer", graph.source, graphReadClosers(b))
		}
	})

	t.Run("impact only, configured: impact opens the source", func(t *testing.T) {
		t.Parallel()
		b, graph, _, impactErr := run(t, impactEnv(nil), false, nil)
		if impactErr != nil {
			t.Fatalf("impact=%v", impactErr)
		}
		t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
		if graph.source == nil || graphReadClosers(b) != 1 {
			t.Fatalf("source=%v closers=%d, want one shared source and closer", graph.source, graphReadClosers(b))
		}
	})

	t.Run("both on, delta reader missing: impact still graph-ready", func(t *testing.T) {
		t.Parallel()
		// Delta stays unconfigured (its reader missing) without
		// opening the graph; the impact ask then opens the same
		// shared source — a delta gap never darkens the pilot.
		b, graph, deltaErr, impactErr := run(t, bothOn(nil), true, deltaMissing())
		if deltaErr != nil || impactErr != nil {
			t.Fatalf("delta=%v impact=%v", deltaErr, impactErr)
		}
		t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
		if graph.source == nil || graphReadClosers(b) != 1 {
			t.Fatalf("source=%v closers=%d, want the impact-asked open", graph.source, graphReadClosers(b))
		}
	})

	t.Run("both on, graph absent: both boot unconfigured", func(t *testing.T) {
		t.Parallel()
		vars := map[string]string{api.DeltaUnionComputeEnvVar: "1", api.ImpactComputeEnvVar: "1"}
		b, graph, deltaErr, impactErr := run(t, vars, true, deltaReady())
		if deltaErr != nil || impactErr != nil {
			t.Fatalf("delta=%v impact=%v, want both lanes booted dark", deltaErr, impactErr)
		}
		if graph.source != nil || graphReadClosers(b) != 0 {
			t.Fatalf("source=%v closers=%d, want nothing opened", graph.source, graphReadClosers(b))
		}
	})

	t.Run("delta on, graph invalid: refusal under the delta flag", func(t *testing.T) {
		t.Parallel()
		_, _, deltaErr, _ := run(t, bothOn(map[string]string{graphread.EnvDatabase: "system"}), true, deltaReady())
		if deltaErr == nil || !strings.Contains(deltaErr.Error(), "delta-union compute") {
			t.Fatalf("delta err = %v, want the first-lane refusal", deltaErr)
		}
	})

	t.Run("delta off, graph invalid: refusal under the impact flag", func(t *testing.T) {
		t.Parallel()
		_, _, _, impactErr := run(t, impactEnv(map[string]string{graphread.EnvDatabase: "system"}), false, nil)
		if impactErr == nil || !strings.Contains(impactErr.Error(), api.ImpactComputeEnvVar) {
			t.Fatalf("impact err = %v, want the impact-flag refusal", impactErr)
		}
	})
}
