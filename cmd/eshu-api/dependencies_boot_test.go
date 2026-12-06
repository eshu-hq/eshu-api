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
	"sync/atomic"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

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
	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(core.Close)
	srv := api.NewServer(core.URL, "test-key")
	if err := applyDependenciesCompute(srv, get, "test-key", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want degraded boot", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) || !strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want missing %s, graph_ready=false, and library=false", logs.String(), graphread.EnvURI)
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
	if hits := coreHits.Load(); hits != 0 {
		t.Errorf("core hits = %d, want 0 on degraded absent-graph 503", hits)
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
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"library":true`) {
		t.Errorf("logs = %s, want graph_ready=true and library=true", logs.String())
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

// TestApplyDependenciesComputeNilLoggerAndErrors pins the nil-logger
// fallback and the boot refusal branches for a broken scoped-token
// registry and a graph open error.
func TestApplyDependenciesComputeNilLoggerAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("nil logger falls back to discard", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(map[string]string{api.DependenciesComputeEnvVar: "1"})
		srv := api.NewServer("http://core.invalid", "key")
		if err := applyDependenciesCompute(srv, get, "key", newGraphReadRuntime(&boot{}, get), nil, nil); err != nil {
			t.Fatalf("nil logger err = %v, want nil", err)
		}
	})

	t.Run("broken scoped token registry refuses boot", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(dependenciesEnv(map[string]string{
			scopedTokensFileEnv: "/nonexistent/scoped-tokens.json",
		}))
		b := &boot{}
		graph := newGraphReadRuntime(b, get)
		srv := api.NewServer("http://core.invalid", "key")
		err := applyDependenciesCompute(srv, get, "key", graph, &supplyChainChainSource{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err == nil || !strings.Contains(err.Error(), "scoped-token chain") {
			t.Fatalf("err = %v, want refusal naming scoped-token chain", err)
		}
		if graph.source != nil || len(b.closers()) != 0 {
			t.Errorf("graph opened or closer registered on scoped-token refusal: src=%v closers=%d", graph.source, len(b.closers()))
		}
	})

	t.Run("graph open error refuses boot", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(dependenciesEnv(nil))
		b := &boot{}
		graph := newGraphReadRuntime(b, get)
		openBoom := errors.New("driver dial setup refused")
		graph.openSource = func(graphread.Config) (*graphread.Source, error) {
			return nil, openBoom
		}
		srv := api.NewServer("http://core.invalid", "key")
		err := applyDependenciesCompute(srv, get, "key", graph, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if !errors.Is(err, openBoom) || !strings.Contains(err.Error(), api.DependenciesComputeEnvVar) {
			t.Fatalf("err = %v, want %v wrapped under %s", err, openBoom, api.DependenciesComputeEnvVar)
		}
		if len(b.closers()) != 0 {
			t.Errorf("closers = %d, want 0 on graph open error", len(b.closers()))
		}
	})
}

// TestApplyDependenciesComputeServesWiredGraphAndDeadlinePolicy drives
// applyDependenciesCompute through buildDependenciesMuxForFlag and
// invokes srv.Handler on GET /api/v0/dependencies with an injected fake
// graph session. It pins:
//   - (a) happy path returns 200, executes a query on the injected fake
//     graph session, and makes 0 core hits (catches Graph: nil);
//   - (b) an expired caller deadline returns core's fixed 500
//     ("dependency graph read failed") rather than 504 (catches dropping
//     QueryRunner's default parent-first caller-deadline policy);
//   - (c) a server-side ErrGraphReadDeadline returns 504.
func TestApplyDependenciesComputeServesWiredGraphAndDeadlinePolicy(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T, fake *fakeGraphFactory) (http.Handler, *atomic.Int64) {
		t.Helper()
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(core.Close)

		get := bootEnv(dependenciesEnv(nil))
		b := &boot{}
		graph := newGraphReadRuntime(b, get)
		graph.openSource = func(cfg graphread.Config) (*graphread.Source, error) {
			return graphread.NewSource(fake, cfg)
		}
		srv := api.NewServer(core.URL, "key")
		if err := applyDependenciesCompute(srv, get, "key", graph, nil, discardLog()); err != nil {
			t.Fatalf("applyDependenciesCompute: %v", err)
		}
		t.Cleanup(func() {
			if graph.source != nil {
				_ = graph.source.Close(context.Background())
			}
		})
		return srv.Handler(api.DefaultV0Sunset), &coreHits
	}

	t.Run("happy path executes injected graph session with zero core hits", func(t *testing.T) {
		t.Parallel()
		fake := &fakeGraphFactory{}
		handler, coreHits := setup(t, fake)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/dependencies?limit=10", nil)
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"dependencies"`) {
			t.Fatalf("happy path = %d %q, want 200 with dependencies payload", rec.Code, rec.Body.String())
		}
		opened, _, runs := fake.counts()
		if opened != 1 || runs != 1 {
			t.Fatalf("fake graph counts = (opened=%d, runs=%d), want (1, 1)", opened, runs)
		}
		if hits := coreHits.Load(); hits != 0 {
			t.Errorf("core hits = %d, want 0", hits)
		}
	})

	t.Run("expired caller deadline returns core fixed 500 not 504", func(t *testing.T) {
		t.Parallel()
		fake := &fakeGraphFactory{}
		handler, coreHits := setup(t, fake)

		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		req := httptest.NewRequest(http.MethodGet, "/api/v0/dependencies?limit=10", nil).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "dependency graph read failed") {
			t.Fatalf("expired caller deadline = %d %q, want 500 with \"dependency graph read failed\" (not 504)", rec.Code, rec.Body.String())
		}
		if opened, _, runs := fake.counts(); opened != 0 || runs != 0 {
			t.Fatalf("fake graph counts = (opened=%d, runs=%d), want (0, 0) on already-expired caller deadline", opened, runs)
		}
		if hits := coreHits.Load(); hits != 0 {
			t.Errorf("core hits = %d, want 0", hits)
		}
	})

	t.Run("server-side ErrGraphReadDeadline returns 504", func(t *testing.T) {
		t.Parallel()
		fake := &fakeGraphFactory{
			runErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"},
		}
		handler, coreHits := setup(t, fake)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/dependencies?limit=10", nil)
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("server-side deadline = %d %q, want 504", rec.Code, rec.Body.String())
		}
		if _, _, runs := fake.counts(); runs != 1 {
			t.Fatalf("fake graph runs = %d, want 1", runs)
		}
		if hits := coreHits.Load(); hits != 0 {
			t.Errorf("core hits = %d, want 0", hits)
		}
	})
}

// TestDependenciesRequestBudgetUnderServerWriteTimeout pins the invariant
// documented on api.DependenciesRequestBudget: the per-call budget must
// stay strictly under serverWriteTimeout so the server can always write
// the retryable budget-expiry 503 before net/http closes the connection.
func TestDependenciesRequestBudgetUnderServerWriteTimeout(t *testing.T) {
	t.Parallel()

	if api.DependenciesRequestBudget >= serverWriteTimeout {
		t.Fatalf("api.DependenciesRequestBudget = %v, want strictly less than serverWriteTimeout (%v)", api.DependenciesRequestBudget, serverWriteTimeout)
	}
}
