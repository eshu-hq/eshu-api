// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// fakeGraphFactory is a graphread.SessionFactory double for the
// status graph boot seams: one canned row set, counted contact.
type fakeGraphFactory struct {
	mu     sync.Mutex
	opened int
	closed int
	runs   int
	rows   []map[string]any
	runErr error
}

func (f *fakeGraphFactory) NewReadSession(context.Context) graphread.Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened++
	return &fakeGraphSession{f: f}
}

func (f *fakeGraphFactory) Close(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed++
	return nil
}

func (f *fakeGraphFactory) counts() (opened, closed, runs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opened, f.closed, f.runs
}

type fakeGraphSession struct{ f *fakeGraphFactory }

func (s *fakeGraphSession) Run(_ context.Context, _ string, _ map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.runs++
	return s.f.rows, s.f.runErr
}

func (s *fakeGraphSession) Close(context.Context) error { return nil }

// fakeStatusGraphConfig loads a valid graph config through the
// real loader over a fixed environment.
func fakeStatusGraphConfig(t *testing.T) graphread.Config {
	t.Helper()
	cfg, enabled, err := graphread.LoadConfig(func(key string) string {
		return map[string]string{
			graphread.EnvURI:      "bolt://graph.invalid:7687",
			graphread.EnvUsername: "reader",
			graphread.EnvPassword: "pw",
			graphread.EnvDatabase: "neo4j",
		}[key]
	}, "neo4j")
	if err != nil || !enabled {
		t.Fatalf("LoadConfig: (%v, %v)", enabled, err)
	}
	return cfg
}

// newFakeStatusGraphRuntime builds a runtime over one fake
// factory, returning the runtime and the boot that records its
// closers.
func newFakeStatusGraphRuntime(t *testing.T, fake *fakeGraphFactory, shared *graphread.Source) (*statusGraphRuntime, *boot) {
	t.Helper()
	b := &boot{}
	rt := newStatusGraphRuntime(b, func(string) string { return "" }, shared, discardLog())
	cfg := fakeStatusGraphConfig(t)
	rt.load = func(func(string) string, string) (graphread.Config, bool, error) { return cfg, true, nil }
	rt.open = func(got graphread.Config) (*graphread.StatusRunner, error) {
		return graphread.NewStatusRunner(fake, got)
	}
	return rt, b
}

// TestStatusGraphRuntimeNotEnabledIsMissing: no graph variables
// opens nothing, probes nothing, and names the missing URI.
func TestStatusGraphRuntimeNotEnabledIsMissing(t *testing.T) {
	t.Parallel()

	b := &boot{}
	rt := newStatusGraphRuntime(b, func(string) string { return "" }, nil, discardLog())
	rt.load = func(func(string) string, string) (graphread.Config, bool, error) {
		return graphread.Config{}, false, nil
	}
	rt.open = func(graphread.Config) (*graphread.StatusRunner, error) {
		t.Fatal("open called while the graph lane is unconfigured")
		return nil, nil
	}
	query, missing, err := rt.source()
	if err != nil || query != nil || len(missing) != 1 || !strings.Contains(missing[0], graphread.EnvURI) {
		t.Fatalf("source = (%v, %v, %v), want the graph-read missing piece", query, missing, err)
	}
	if len(b.pools) != 0 {
		t.Errorf("pools = %v, want none", closerNames(b))
	}
}

// TestStatusGraphRuntimeConfigErrorRefusesBoot: a half-written
// graph credential set is an operator error, never a degradation.
func TestStatusGraphRuntimeConfigErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	boom := errors.New("graph config refused")
	rt := newStatusGraphRuntime(&boot{}, func(string) string { return "" }, nil, discardLog())
	rt.load = func(func(string) string, string) (graphread.Config, bool, error) {
		return graphread.Config{}, false, boom
	}
	if _, _, err := rt.source(); !errors.Is(err, boom) {
		t.Fatalf("source err = %v, want the config refusal", err)
	}
}

// TestStatusGraphRuntimeOwnPoolProbesAndJoinsDrain: with no
// delta-union pool to share, the lane opens its own, probes it
// with the allowlisted count, and registers the drain closer;
// the source is memoized.
func TestStatusGraphRuntimeOwnPoolProbesAndJoinsDrain(t *testing.T) {
	t.Parallel()

	fake := &fakeGraphFactory{rows: []map[string]any{{"count": int64(3)}}}
	rt, b := newFakeStatusGraphRuntime(t, fake, nil)
	query, missing, err := rt.source()
	if err != nil || query == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want a ready graph", query, missing, err)
	}
	if !slices.Contains(closerNames(b), statusGraphPoolCloser) {
		t.Errorf("closers = %v, want %s (pool joins the drain)", closerNames(b), statusGraphPoolCloser)
	}
	if _, _, runs := fake.counts(); runs != 1 {
		t.Errorf("probe runs = %d, want exactly the one count probe", runs)
	}
	if again, _, _ := rt.source(); again != query {
		t.Error("second source call rebuilt the graph; want memoized")
	}
	if _, _, runs := fake.counts(); runs != 1 {
		t.Errorf("probe runs after memoized call = %d, want 1", runs)
	}
	for _, pool := range b.pools {
		pool.close(context.Background())
	}
	if _, closed, _ := fake.counts(); closed != 1 {
		t.Errorf("factory closes after drain closer = %d, want the pool close (1)", closed)
	}
}

// TestStatusGraphRuntimeProbeFailureClosesOwnPool: a probe that
// fails (graph down, credential refused, or no count row) is a
// missing piece with a closed reason; the dedicated pool closes
// again and never joins the drain.
func TestStatusGraphRuntimeProbeFailureClosesOwnPool(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		fake *fakeGraphFactory
	}{
		{"driver error", &fakeGraphFactory{runErr: errors.New("dial refused at secret-host")}},
		{"no count row", &fakeGraphFactory{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rt, b := newFakeStatusGraphRuntime(t, tc.fake, nil)
			query, missing, err := rt.source()
			if err != nil || query != nil || len(missing) != 1 {
				t.Fatalf("source = (%v, %v, %v), want one missing piece", query, missing, err)
			}
			if !strings.Contains(missing[0], "graph probe") || strings.Contains(missing[0], "secret-host") {
				t.Errorf("missing = %q, want a closed graph-probe reason with no driver text", missing[0])
			}
			if len(b.pools) != 0 {
				t.Errorf("closers = %v, want none for a failed-probe pool", closerNames(b))
			}
			if _, closed, _ := tc.fake.counts(); closed != 1 {
				t.Errorf("factory closes = %d, want the failed pool closed once", closed)
			}
		})
	}
}

// TestStatusGraphRuntimeSharesDeltaPool: a shared source's delta
// runner is derived, probed through the same factory, and
// registers no closer of its own.
func TestStatusGraphRuntimeSharesDeltaPool(t *testing.T) {
	t.Parallel()

	fake := &fakeGraphFactory{rows: []map[string]any{{"count": int64(1)}}}
	shared, err := graphread.NewSource(fake, fakeStatusGraphConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	rt, b := newFakeStatusGraphRuntime(t, &fakeGraphFactory{}, shared)
	rt.open = func(graphread.Config) (*graphread.StatusRunner, error) {
		t.Fatal("open called with a shared delta-union pool available")
		return nil, nil
	}
	query, missing, err := rt.source()
	if err != nil || query == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want the shared graph ready", query, missing, err)
	}
	if len(b.pools) != 0 {
		t.Errorf("closers = %v, want none (graph_read owns the shared pool)", closerNames(b))
	}
	if _, _, runs := fake.counts(); runs != 1 {
		t.Errorf("shared-factory probe runs = %d, want 1", runs)
	}
}

// TestStatusGraphRuntimeEdges pins the remaining boot seams: a
// nil logger discards, an open failure refuses, a deadline probe
// failure names the deadline reason, and a source that returns
// nothing at all degrades to a missing piece.
func TestStatusGraphRuntimeEdges(t *testing.T) {
	t.Parallel()

	rt := newStatusGraphRuntime(&boot{}, func(string) string { return "" }, nil, nil)
	if rt.log == nil {
		t.Fatal("nil log was not replaced with a discard logger")
	}
	boom := errors.New("open refused")
	rt.load = func(func(string) string, string) (graphread.Config, bool, error) {
		return fakeStatusGraphConfig(t), true, nil
	}
	rt.open = func(graphread.Config) (*graphread.StatusRunner, error) { return nil, boom }
	if _, _, err := rt.source(); !errors.Is(err, boom) {
		t.Fatalf("open failure = %v, want the refusal", err)
	}
	if got := statusGraphProbeReason(context.DeadlineExceeded); got != "deadline" {
		t.Errorf("deadline probe reason = %q, want deadline", got)
	}
	if _, missing, err := statusLaneGraph(func() (localquery.GraphQuery, []string, error) { return nil, nil, nil }); err != nil || len(missing) != 1 {
		t.Errorf("empty source = (%v, %v), want one synthesized missing piece", missing, err)
	}
	if _, missing, err := statusLaneGraph(nil); err != nil || len(missing) != 1 {
		t.Errorf("nil source = (%v, %v), want one missing piece", missing, err)
	}
}

// countingStatusGraphSource counts graph-source calls for the
// apply legs.
type countingStatusGraphSource struct {
	calls   int
	query   localquery.GraphQuery
	missing []string
	err     error
}

func (c *countingStatusGraphSource) source() (localquery.GraphQuery, []string, error) {
	c.calls++
	return c.query, c.missing, c.err
}

// fakeBootGraphQuery is a canned GraphQuery for apply-level legs.
type fakeBootGraphQuery struct{}

func (fakeBootGraphQuery) Run(context.Context, string, map[string]any) ([]map[string]any, error) {
	return nil, nil
}

func (fakeBootGraphQuery) RunSingle(context.Context, string, map[string]any) (map[string]any, error) {
	return map[string]any{"count": int64(1)}, nil
}

// TestApplyStatusComputeAbsentGraphURISkipsGraphSource pins DERIVED-1:
// when ESHU_API_GRAPH_READ_URI is absent, the graph source is never called.
func TestApplyStatusComputeAbsentGraphURISkipsGraphSource(t *testing.T) {
	t.Parallel()

	graphs := &countingStatusGraphSource{}
	srv := api.NewServer("key")
	env := bootEnv(map[string]string{graphread.EnvMaxConns: "4"})
	if err := applyStatusComputeChained(srv, env, "key", missingStatusSource(t), nil, graphs.source, discardLog()); err != nil {
		t.Fatalf("absent graph URI: err = %v, want nil", err)
	}
	if graphs.calls != 0 {
		t.Errorf("graph source calls = %d, want 0 when %s is absent", graphs.calls, graphread.EnvURI)
	}
}

// TestApplyStatusComputeOnGraphReadyMatrix: graph readiness rides
// the apply log line, a missing graph leaves the graph leaves on
// the local 503 (never a degraded 200 through the real mux
// build), and a ready graph still cannot serve without the
// store.
func TestApplyStatusComputeOnGraphReadyMatrix(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		graphs  *countingStatusGraphSource
		wantLog string
	}{
		{"graph ready", &countingStatusGraphSource{query: fakeBootGraphQuery{}}, `"graph_ready":true`},
		{"graph missing", &countingStatusGraphSource{missing: []string{"graph read (ESHU_API_GRAPH_READ_URI)"}}, `"graph_ready":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var logBuf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logBuf, nil))
			_, hits := countingCore(t)
			srv := api.NewServer("key")
			env := bootEnv(map[string]string{graphread.EnvURI: "bolt://127.0.0.1:1"})
			if err := applyStatusComputeChained(srv, env, "key", missingStatusSource(t), nil, tc.graphs.source, log); err != nil {
				t.Fatalf("apply: err = %v, want nil", err)
			}
			if !strings.Contains(logBuf.String(), tc.wantLog) {
				t.Errorf("log lacks %s:\n%s", tc.wantLog, logBuf.String())
			}
			if tc.graphs.calls != 1 {
				t.Errorf("graph source calls = %d, want 1", tc.graphs.calls)
			}
			for _, target := range []string{"/api/v0/status/hosted-readiness", "/api/v0/status/index", "/api/v0/index-status"} {
				rec := bootServeSupply(srv, "key", target)
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s = %d %.160q, want the local 503 (no store in this boot), never a degraded 200", target, rec.Code, rec.Body.String())
				}
			}
			rec := bootServeSupply(srv, "key", "/api/v0/status/ingesters")
			if rec.Code != http.StatusOK {
				t.Errorf("ingesters list = %d, want the static local 200", rec.Code)
			}
			if hits.Load() != 0 {
				t.Errorf("core hits = %d, want 0", hits.Load())
			}
		})
	}
}

// TestApplyStatusComputeOnGraphRefusalRefusesBoot: a graph config
// refusal fails the apply.
func TestApplyStatusComputeOnGraphRefusalRefusesBoot(t *testing.T) {
	t.Parallel()

	boom := errors.New("graph config refused")
	graphs := &countingStatusGraphSource{err: boom}
	srv := api.NewServer("key")
	env := bootEnv(map[string]string{graphread.EnvURI: "bolt://127.0.0.1:1"})
	err := applyStatusComputeChained(srv, env, "key", missingStatusSource(t), nil, graphs.source, discardLog())
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "status compute") {
		t.Fatalf("apply err = %v, want the graph refusal for status compute", err)
	}
}
