// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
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
	if err := applyImpactCompute(srv, env.get, "key", graph, &boot{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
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
	if err := applyImpactCompute(srv, get, "", graph, &boot{}, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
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
	err := applyImpactCompute(srv, get, "key", graph, &boot{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	if err := applyImpactCompute(srv, get, "key", graph, &boot{}, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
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
// wires graph-ready with no borrowed DB.
func TestApplyImpactComputeWiresGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(impactEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyImpactCompute(srv, get, "key", graph, b, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if graph.source == nil {
		t.Fatal("the shared source did not open")
	}
	t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_borrowed":false`) {
		t.Errorf("logs = %s, want graph_ready=true and db_borrowed=false", logs.String())
	}
}

// TestApplyImpactComputeBorrowsProbedSupplyDB pins ruling Q2.1:
// a supply reader already built and probed ready lends its DB,
// and the impact step never calls the supply source itself.
func TestApplyImpactComputeBorrowsProbedSupplyDB(t *testing.T) {
	t.Parallel()

	db, err := sql.Open("pgx", "postgres://borrow:borrow@127.0.0.1:1/borrow?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("open dead DB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	supply := &supplyChainReaderRuntime{reader: &supplyChainReader{DB: db}}
	b := &boot{supplyChainReader: supply}

	get := bootEnv(impactEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyImpactCompute(srv, get, "key", graph, b, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if supply.built {
		t.Error("the impact step called the supply source; it must only read the memoized reader")
	}
	if !strings.Contains(logs.String(), `"db_borrowed":true`) {
		t.Errorf("logs = %s, want db_borrowed=true", logs.String())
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
// configured, absent, invalid}. The supply ready/not axis is
// pinned by TestApplyImpactComputeBorrowsProbedSupplyDB and
// TestApplyImpactComputeWiresGraphReady (db_borrowed true/false,
// pilot readiness unaffected). Invariants: an invalid graph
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
		impactErr := applyImpactCompute(srv, get, "key", graph, b, nil, discard)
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

// TestImpactBorrowedReader pins the nil-safe borrow accessor.
func TestImpactBorrowedReader(t *testing.T) {
	t.Parallel()

	if db, inst := impactBorrowedReader(nil); db != nil || inst != nil {
		t.Errorf("nil boot = (%v, %v), want (nil, nil)", db, inst)
	}
	if db, inst := impactBorrowedReader(&boot{}); db != nil || inst != nil {
		t.Errorf("no supply runtime = (%v, %v), want (nil, nil)", db, inst)
	}
	if db, inst := impactBorrowedReader(&boot{supplyChainReader: &supplyChainReaderRuntime{}}); db != nil || inst != nil {
		t.Errorf("unprobed reader = (%v, %v), want (nil, nil)", db, inst)
	}
}
