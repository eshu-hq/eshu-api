// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

func runtimeDeclReq(body, auth string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/runtime-declarations/query", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

func TestRuntimeDeclarationsInitRegistersWaveLaneWirer(t *testing.T) {
	t.Parallel()

	if waveLaneWirers[api.WaveLaneRuntimeDeclarations] == nil {
		t.Fatal("init() did not register WaveLaneRuntimeDeclarations wirer")
	}
}

func TestRuntimeDeclarationsBootOffTouchesNoGraph(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: graphEnv(nil)}
	b := &boot{}
	graph, opens := findingsFakeGraphRuntime(b, env.get, &fakeGraphFactory{})
	srv := api.NewServer(core.URL, "key")
	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
	}
	if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
		Boot:         b,
		Server:       srv,
		Getenv:       env.get,
		APIKey:       "key",
		Graph:        graph,
		SupplyChains: &supplyChainChainSource{},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	if *opens != 0 || graph.loadBuilt {
		t.Fatalf("OFF touched graph: opens=%d loadBuilt=%v, want 0 and false", *opens, graph.loadBuilt)
	}
	if names := closerNames(b); len(names) != 0 {
		t.Fatalf("OFF closers = %v, want none", names)
	}
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, runtimeDeclReq(`{}`, "Bearer key"))
	if rec.Code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("OFF response = %d coreHits=%d, want 200 core forward", rec.Code, hits.Load())
	}
}

func TestRuntimeDeclarationsBootOnUnconfiguredAndMissingGraphFailClosed(t *testing.T) {
	t.Parallel()

	t.Run("missing enforcement source stays unwired and rejects 401 at gate without touching graph", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		b := &boot{}
		get := bootEnv(graphEnv(map[string]string{api.RuntimeDeclarationsComputeEnvVar: "1"}))
		graph, opens := findingsFakeGraphRuntime(b, get, &fakeGraphFactory{})
		log, buf := bootLog()
		srv := api.NewServer(core.URL, "")
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
		}
		if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: get, APIKey: "", Graph: graph, SupplyChains: &supplyChainChainSource{}, Log: log,
		}); err != nil {
			t.Fatalf("err = %v", err)
		}
		if *opens != 0 || graph.loadBuilt {
			t.Fatalf("no enforcement source touched graph: opens=%d loadBuilt=%v", *opens, graph.loadBuilt)
		}
		if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), "enforcement source") {
			t.Errorf("logs = %s, want missing enforcement source error", buf.String())
		}
		handler := srv.Handler(api.DefaultV0Sunset)
		for _, auth := range []string{"", "Bearer any-key"} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, runtimeDeclReq(`{}`, auth))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("auth=%q status = %d, want 401 at W8b gate with zero core hits", auth, rec.Code)
			}
		}
	})

	t.Run("telemetry build failure refuses boot cleanly", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		get := bootEnv(graphEnv(map[string]string{api.RuntimeDeclarationsComputeEnvVar: "1"}))
		graph, _ := findingsFakeGraphRuntime(b, get, &fakeGraphFactory{})
		srv := api.NewServer("http://core.invalid", "key")
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
		}
		errBoom := errors.New("otel boom")
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: graph, SupplyChains: &supplyChainChainSource{},
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, errBoom
			},
		})
		if !errors.Is(err, errBoom) {
			t.Fatalf("err = %v, want %v", err, errBoom)
		}
	})

	t.Run("missing graph URI or nil graph runtime fails closed locally with 503", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name      string
			nilGraph  bool
			nilSource bool
		}{
			{"unset_uri", false, false},
			{"nil_graph_runtime", true, false},
			{"nil_opened_source", false, true},
		} {
			core := screamingCore(t)
			vars := map[string]string{api.RuntimeDeclarationsComputeEnvVar: "true"}
			if tc.nilSource {
				vars = graphEnv(vars)
			}
			get := bootEnv(vars)
			b := &boot{}
			var graph *graphReadRuntime
			if !tc.nilGraph {
				graph = newGraphReadRuntime(b, get)
				if tc.nilSource {
					graph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, nil }
				}
			}
			log, buf := bootLog()
			srv := api.NewServer(core.URL, "key")
			wirers := map[api.WaveComputeLane]waveLaneWirer{
				api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
			}
			err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: graph, SupplyChains: &supplyChainChainSource{}, Log: log,
			})
			if err != nil {
				core.Close()
				t.Fatalf("%s: err = %v", tc.name, err)
			}
			rec := httptest.NewRecorder()
			srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, runtimeDeclReq(`{}`, "Bearer key"))
			core.Close()
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("%s: status=%d body=%q, want local unconfigured 503", tc.name, rec.Code, rec.Body.String())
			}
			if !strings.Contains(buf.String(), graphread.EnvURI) {
				t.Errorf("%s: logs=%s, want missing %s", tc.name, buf.String(), graphread.EnvURI)
			}
		}
	})
}

func TestRuntimeDeclarationsBootOnRefusesInvalidConfigs(t *testing.T) {
	t.Parallel()

	t.Run("invalid graph config refuses boot under flag name", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(map[string]string{
			api.RuntimeDeclarationsComputeEnvVar: "1",
			graphread.EnvURI:                     "http://bad-scheme:7687",
			graphBackendEnvVar:                   "neo4j",
		})
		b := &boot{}
		srv := api.NewServer("http://core.invalid", "key")
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
		}
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: get, APIKey: "key",
			Graph:        newGraphReadRuntime(b, get),
			SupplyChains: &supplyChainChainSource{},
		})
		if err == nil || !strings.Contains(err.Error(), api.RuntimeDeclarationsComputeEnvVar) {
			t.Fatalf("err = %v, want boot refusal naming %s", err, api.RuntimeDeclarationsComputeEnvVar)
		}
	})

	t.Run("graph open error refuses boot", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(graphEnv(map[string]string{api.RuntimeDeclarationsComputeEnvVar: "1"}))
		b := &boot{}
		rt := newGraphReadRuntime(b, get)
		rt.openSource = func(graphread.Config) (*graphread.Source, error) {
			return nil, errors.New("driver open boom")
		}
		srv := api.NewServer("http://core.invalid", "key")
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
		}
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: get, APIKey: "key",
			Graph:        rt,
			SupplyChains: &supplyChainChainSource{},
		})
		if err == nil || !strings.Contains(err.Error(), "driver open boom") {
			t.Fatalf("err = %v, want driver open error", err)
		}
	})

	t.Run("broken scoped token registry refuses boot", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(graphEnv(map[string]string{
			api.RuntimeDeclarationsComputeEnvVar: "1",
			scopedTokensFileEnv:                  "/nonexistent/eshu-scoped-tokens.json",
		}))
		b := &boot{}
		srv := api.NewServer("http://core.invalid", "key")
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
		}
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: get, APIKey: "key",
			Graph:        newGraphReadRuntime(b, get),
			SupplyChains: &supplyChainChainSource{},
		})
		if err == nil || !strings.Contains(err.Error(), api.RuntimeDeclarationsComputeEnvVar) {
			t.Fatalf("err = %v, want scoped-token refusal naming %s", err, api.RuntimeDeclarationsComputeEnvVar)
		}
	})
}

func TestRuntimeDeclarationsBootOnServesLocallySharingGraphAndSpan(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	get := bootEnv(graphEnv(map[string]string{api.RuntimeDeclarationsComputeEnvVar: "true"}))
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	fake := &fakeGraphFactory{rows: []map[string]any{}}
	graph, opens := findingsFakeGraphRuntime(b, get, fake)
	log, buf := bootLog()
	srv := api.NewServer(core.URL, "key")
	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneRuntimeDeclarations: wireRuntimeDeclarationsCompute,
	}
	if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: get, APIKey: "key",
		Graph:        graph,
		SupplyChains: &supplyChainChainSource{},
		Log:          log,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes ON = %v", err)
	}
	if *opens != 1 || graph.source == nil {
		t.Fatalf("graph opens = %d, want 1 shared open", *opens)
	}
	if names := closerNames(b); len(names) != 2 || names[0] != graphReadPoolCloser || names[1] != otelProvidersCloser {
		t.Fatalf("closers = %v, want [%s %s] (0 PG pools)", names, graphReadPoolCloser, otelProvidersCloser)
	}
	if !strings.Contains(buf.String(), `"msg":"wave compute lane wired"`) {
		t.Errorf("logs = %s, want wired info log", buf.String())
	}

	// Second ask reuses the memoized source without opening a second pool.
	if _, err := graph.open(); err != nil || *opens != 1 {
		t.Fatalf("second open = (%v, opens=%d), want memoized single open", err, *opens)
	}

	spanRec := &storespans.RecordingStoreSpans{}
	req := runtimeDeclReq(`{"runtime":"node"}`, "Bearer key")
	req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), spanRec))
	rec := httptest.NewRecorder()
	handler := srv.Handler(api.DefaultV0Sunset)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"declarations":[]`) {
		t.Fatalf("local ON response = %d %q, want 200 empty declarations", rec.Code, rec.Body.String())
	}
	spans := spanRec.Snapshot()
	if len(spans) != 1 || spans[0].Name != graphread.RuntimeDeclarationsSpanName || spans[0].System != storespans.StoreSystemNeo4j {
		t.Fatalf("spans = %+v, want one %s neo4j span", spans, graphread.RuntimeDeclarationsSpanName)
	}
	// Verify Instruments is wired into coreserve so runtime-declaration
	// duration metrics are exposed on /metrics (kills Instruments: nil mutant).
	metricsRec := httptest.NewRecorder()
	handler.ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if metricsRec.Code != http.StatusOK || !strings.Contains(metricsRec.Body.String(), "eshu_dp_runtime_declaration_query_duration_seconds") {
		t.Fatalf("/metrics status=%d missing eshu_dp_runtime_declaration_query_duration_seconds", metricsRec.Code)
	}

	// Verify parent-first caller-deadline policy: a plain expired caller deadline
	// answers core's fixed 500 rather than a bridged 504.
	blockFake := &fakeGraphFactory{runErr: context.DeadlineExceeded}
	b2 := &boot{}
	t.Cleanup(func() { closePools(b2.closers(), poolCloseTimeout, nil) })
	g2, _ := findingsFakeGraphRuntime(b2, get, blockFake)
	srv2 := api.NewServer(core.URL, "key").WithWaveComputeRequestBudget(api.WaveLaneRuntimeDeclarations, 25*time.Millisecond)
	if err := applyWaveComputeLanes(srv2, wirers, waveLaneBootDeps{
		Boot: b2, Server: srv2, Getenv: get, APIKey: "key",
		Graph:        g2,
		SupplyChains: &supplyChainChainSource{},
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes deadline setup = %v", err)
	}
	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	dlReq := runtimeDeclReq(`{"runtime":"node"}`, "Bearer key").WithContext(expiredCtx)
	dlRec := httptest.NewRecorder()
	srv2.Handler(api.DefaultV0Sunset).ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusInternalServerError || !strings.Contains(dlRec.Body.String(), "runtime declaration graph read failed") {
		t.Fatalf("expired plain caller deadline = %d %q, want core-parity fixed 500", dlRec.Code, dlRec.Body.String())
	}
}
