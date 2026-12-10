// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/correlationsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// corrGraphHarness boots the shared correlations runtime with a
// stub pool, a passing probe, and a buildMux seam that records the
// graph argument the runtime hands to the coreserve mux.
type corrGraphHarness struct {
	openCalls atomic.Int32
	muxCalls  atomic.Int32
	graph     coreserve.GraphQuery
}

func (h *corrGraphHarness) resolve(t *testing.T, b *boot, env map[string]string, graph *graphReadRuntime) (http.Handler, []string, string, error) {
	t.Helper()
	srv := api.NewServer("key")
	b.api = srv
	log, buf := bootLog()
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: bootEnv(env), APIKey: "key", Graph: graph, Log: log}
	rt := newCorrelationsLaneRuntime(deps)
	stubDB := newCorrStubDB(t, 2)
	rt.open = func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error) {
		h.openCalls.Add(1)
		return stubDB, nil
	}
	rt.probe = func(context.Context, *sql.DB) (correlationsread.Report, error) {
		return correlationsread.Report{Verdict: correlationsread.VerdictCompatible}, nil
	}
	rt.buildMux = func(_ func(string) string, _ string, _ *sql.DB, graph coreserve.GraphQuery, _ *coreserve.Instruments, _ *slog.Logger) (http.Handler, error) {
		h.muxCalls.Add(1)
		h.graph = graph
		return http.NotFoundHandler(), nil
	}
	handler, missing, err := rt.resolve(b)
	return handler, missing, buf.String(), err
}

func corrGraphEnv(k8s, obs bool, extra map[string]string) map[string]string {
	vars := map[string]string{correlationsread.DSNEnv: corrBootTestDSN}
	if k8s {
		vars[api.KubernetesComputeEnvVar] = "1"
	}
	if obs {
		vars[api.ObservabilityComputeEnvVar] = "1"
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

// TestCorrelationsBootHandsTheOpenedGraphToTheMux proves the
// kubernetes flag ON with a valid graph-read config opens the shared
// graph source once and passes a non-nil runner to the mux, so
// GET /api/v0/kubernetes/topology/{object_id} and the repo_id filter on
// /api/v0/kubernetes/resources serve instead of answering 503.
func TestCorrelationsBootHandsTheOpenedGraphToTheMux(t *testing.T) {
	t.Parallel()
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	env := corrGraphEnv(true, false, graphEnv(nil))
	var h corrGraphHarness
	handler, missing, _, err := h.resolve(t, b, env, newGraphReadRuntime(b, bootEnv(env)))
	if err != nil || len(missing) > 0 || handler == nil {
		t.Fatalf("resolve = handler=%v missing=%v err=%v, want a mounted mux", handler != nil, missing, err)
	}
	if h.graph == nil {
		t.Fatal("mux graph = nil, want the shared graphread runner")
	}
	if _, ok := h.graph.(*graphread.QueryRunner); !ok {
		t.Fatalf("mux graph = %T, want *graphread.QueryRunner", h.graph)
	}
	if got := countClosersNamed(b, graphReadPoolCloser); got != 1 {
		t.Fatalf("%s closers = %d, want 1", graphReadPoolCloser, got)
	}
}

// TestCorrelationsBootWithoutGraphKeepsTheMuxGraphFree proves an
// absent graph opt-in is not a missing piece: the mux still mounts
// (correlations, resources, and resources/summary serve from
// PostgreSQL), the graph argument is an untyped nil so core's
// NewGraphReaders sees nil and answers its own 503 on topology and the
// repo_id filter, and the boot logs the degraded feature set.
func TestCorrelationsBootWithoutGraphKeepsTheMuxGraphFree(t *testing.T) {
	t.Parallel()
	for name, graph := range map[string]func(*boot, map[string]string) *graphReadRuntime{
		"nil runtime": func(*boot, map[string]string) *graphReadRuntime { return nil },
		"absent opt-in": func(b *boot, env map[string]string) *graphReadRuntime {
			return newGraphReadRuntime(b, bootEnv(env))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := &boot{}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			env := corrGraphEnv(true, true, nil)
			var h corrGraphHarness
			handler, missing, logs, err := h.resolve(t, b, env, graph(b, env))
			if err != nil || len(missing) > 0 || handler == nil {
				t.Fatalf("resolve = handler=%v missing=%v err=%v, want a mounted mux", handler != nil, missing, err)
			}
			if h.muxCalls.Load() != 1 {
				t.Fatalf("mux calls = %d, want 1", h.muxCalls.Load())
			}
			if h.graph != nil {
				t.Fatalf("mux graph = %#v, want an untyped nil", h.graph)
			}
			if !strings.Contains(logs, "correlations graph reads are unconfigured") || !strings.Contains(logs, graphread.EnvURI) {
				t.Fatalf("logs = %s, want the degraded-graph warning naming %s", logs, graphread.EnvURI)
			}
			if got := countClosersNamed(b, graphReadPoolCloser); got != 0 {
				t.Fatalf("%s closers = %d, want 0", graphReadPoolCloser, got)
			}
		})
	}
}

// TestCorrelationsBootObservabilityOnlyUsesOptionalGraph pins v0.9.18
// fleet observability graph binding: when only the observability flag is
// ON, the shared graph-read runtime is loaded if configured (so repo_id,
// workload_id, and pagerduty_service_id bindings resolve) and degrades
// cleanly to an untyped nil when unconfigured.
func TestCorrelationsBootObservabilityOnlyUsesOptionalGraph(t *testing.T) {
	t.Parallel()
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	env := corrGraphEnv(false, true, nil)
	graph := newGraphReadRuntime(b, bootEnv(env))
	var loads atomic.Int32
	graph.loadConfig = func(func(string) string, string) (graphread.Config, bool, error) {
		loads.Add(1)
		return graphread.Config{}, false, nil
	}
	var h corrGraphHarness
	if _, missing, _, err := h.resolve(t, b, env, graph); err != nil || len(missing) > 0 {
		t.Fatalf("resolve missing=%v err=%v", missing, err)
	}
	if loads.Load() != 1 || h.graph != nil {
		t.Fatalf("graph loads = %d, mux graph = %v; want 1 and nil", loads.Load(), h.graph)
	}
}

// TestCorrelationsBootRefusesABadGraphBeforeThePoolOpens proves an
// invalid graph config or a failed graph open refuses the boot before
// the correlations reader pool is opened.
func TestCorrelationsBootRefusesABadGraphBeforeThePoolOpens(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	cases := map[string]func(*boot, map[string]string) *graphReadRuntime{
		"invalid config": func(b *boot, env map[string]string) *graphReadRuntime {
			return newGraphReadRuntime(b, bootEnv(env))
		},
		"open failure": func(b *boot, env map[string]string) *graphReadRuntime {
			rt := newGraphReadRuntime(b, bootEnv(env))
			rt.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
			return rt
		},
	}
	for name, graph := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := &boot{}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			extra := graphEnv(nil)
			if name == "invalid config" {
				extra[graphread.EnvURI] = ":::bogus:::"
			}
			env := corrGraphEnv(true, false, extra)
			var h corrGraphHarness
			_, _, _, err := h.resolve(t, b, env, graph(b, env))
			if err == nil || !strings.Contains(err.Error(), api.KubernetesComputeEnvVar) {
				t.Fatalf("err = %v, want a refusal naming %s", err, api.KubernetesComputeEnvVar)
			}
			if name == "open failure" && !errors.Is(err, boom) {
				t.Fatalf("err = %v, want wrapped %v", err, boom)
			}
			if h.openCalls.Load() != 0 || h.muxCalls.Load() != 0 {
				t.Fatalf("open=%d mux=%d, want 0/0 (graph refusal first)", h.openCalls.Load(), h.muxCalls.Load())
			}
		})
	}
}

// TestCorrelationsMuxDepsCarryTheGraphOnNeo4j pins the coreserve deps:
// the graph passes through unchanged and the backend is Neo4j (an
// empty GraphBackend would select core's NornicDB dialect).
func TestCorrelationsMuxDepsCarryTheGraphOnNeo4j(t *testing.T) {
	t.Parallel()
	runner := (&graphread.QueryRunner{}).WithSpanName(kubernetesGraphSpanName)
	deps := correlationsMuxDeps(bootEnv(nil), "key", nil, runner, nil, nil)
	if deps.Graph != coreserve.GraphQuery(runner) {
		t.Fatalf("deps.Graph = %v, want the runner", deps.Graph)
	}
	if deps.GraphBackend != coreserve.GraphBackendNeo4j {
		t.Fatalf("deps.GraphBackend = %q, want %q", deps.GraphBackend, coreserve.GraphBackendNeo4j)
	}
	if nilDeps := correlationsMuxDeps(bootEnv(nil), "key", nil, nil, nil, nil); nilDeps.Graph != nil {
		t.Fatalf("nil graph deps.Graph = %#v, want untyped nil", nilDeps.Graph)
	}
}
