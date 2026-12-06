// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

var imagesWaveLanes = []api.WaveComputeLane{
	api.WaveLaneImages,
	api.WaveLaneImagesTagHistory,
}

func imagesWirerMap() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneImages:           wireImagesWaveLane,
		api.WaveLaneImagesTagHistory: wireImagesTagHistoryWaveLane,
	}
}

func imagesAllOnEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	delete(vars, api.DeltaUnionComputeEnvVar)
	vars[api.ImagesComputeEnvVar] = "1"
	vars[api.ImagesTagHistoryComputeEnvVar] = "true"
	return vars
}

func TestImagesInitRegistersWaveLaneWirers(t *testing.T) {
	t.Parallel()
	for _, lane := range imagesWaveLanes {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("init() did not register %s wirer", lane)
		}
	}
}

func TestImagesBootOffOpensNothingAndForwardsUnchanged(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	vars := imagesAllOnEnv(map[string]string{"ESHU_API_ADMIN_READ_DSN": "postgres://u:secret@h/db"})
	vars[api.ImagesComputeEnvVar] = ""
	vars[api.ImagesTagHistoryComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	b := &boot{}
	graph, opens := findingsFakeGraphRuntime(b, env.get, &fakeGraphFactory{})
	srv := api.NewServer(core.URL, "key")

	if err := applyWaveComputeLanes(srv, imagesWirerMap(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key", Graph: graph,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes(OFF): %v", err)
	}
	if *opens != 0 || graph.loadBuilt || len(b.pools) != 0 || len(b.wavePrimaryPools) != 0 {
		t.Fatalf("OFF touched stores: opens=%d loadBuilt=%v pools=%d wavePrimary=%d",
			*opens, graph.loadBuilt, len(b.pools), len(b.wavePrimaryPools))
	}
	for k := range env.keys() {
		if strings.HasPrefix(k, "ESHU_API_GRAPH_READ_") || strings.Contains(k, "DSN") || k == g2PureQueryProfileEnv {
			t.Errorf("OFF read unexpected env %q", k)
		}
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, target := range []string{"/api/v0/images", "/api/v0/images/tag-history?repository_id=oci-registry://ghcr.io/a/b&tag=v1"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(http.MethodGet, target, "", "Bearer key"))
		if rec.Code != http.StatusOK {
			t.Fatalf("OFF %s = %d, want 200 core forward", target, rec.Code)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("OFF core hits = %d, want 2", hits.Load())
	}
}

func TestImagesBootInvalidProfileRefusesBoot(t *testing.T) {
	t.Parallel()
	for _, lane := range imagesWaveLanes {
		t.Run(string(lane), func(t *testing.T) {
			t.Parallel()
			flag := api.WaveComputeEnvVar(lane)
			env := bootEnv(map[string]string{
				flag:                  "1",
				g2PureQueryProfileEnv: "local_lightweight",
			})
			srv := api.NewServer("http://core.invalid", "key")
			err := applyWaveComputeLanes(srv, imagesWirerMap(), waveLaneBootDeps{
				Boot: &boot{}, Server: srv, Getenv: env, APIKey: "key",
			})
			if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), flag) {
				t.Fatalf("%s invalid profile err = %v, want refusal naming %s and %s", lane, err, g2PureQueryProfileEnv, flag)
			}
		})
	}
}

func TestImagesBootFailClosedUnwiredWhenAPIKeyOrGraphMissing(t *testing.T) {
	t.Parallel()

	t.Run("missing apiKey stays unwired without touching graph and rejects 401 at gate", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		defer core.Close()
		b := &boot{}
		get := bootEnv(imagesAllOnEnv(nil))
		graph, opens := findingsFakeGraphRuntime(b, get, &fakeGraphFactory{})
		log, buf := bootLog()
		srv := api.NewServer(core.URL, "")
		if err := applyWaveComputeLanes(srv, imagesWirerMap(), waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: get, APIKey: "", Graph: graph, Log: log,
		}); err != nil {
			t.Fatalf("missing apiKey must not refuse boot: %v", err)
		}
		if *opens != 0 || graph.loadBuilt || len(b.pools) != 0 {
			t.Fatalf("missing apiKey touched stores: opens=%d loadBuilt=%v pools=%d", *opens, graph.loadBuilt, len(b.pools))
		}
		if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), "enforcement source") {
			t.Errorf("logs = %s, want missing enforcement source ERROR", buf.String())
		}
		h := srv.Handler(api.DefaultV0Sunset)
		for _, target := range []string{"/api/v0/images", "/api/v0/images/tag-history"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveBootReq(http.MethodGet, target, "", "Bearer any"))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s status=%d, want 401", target, rec.Code)
			}
		}
	})

	t.Run("unset graph URI, nil graph runtime, or nil opened source fails closed locally 503", func(t *testing.T) {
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
			vars := map[string]string{
				api.ImagesComputeEnvVar:           "1",
				api.ImagesTagHistoryComputeEnvVar: "true",
			}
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
			err := applyWaveComputeLanes(srv, imagesWirerMap(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: graph, Log: log,
			})
			if err != nil {
				core.Close()
				t.Fatalf("%s: unexpected boot err=%v", tc.name, err)
			}
			h := srv.Handler(api.DefaultV0Sunset)
			for _, target := range []string{"/api/v0/images", "/api/v0/images/tag-history"} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveBootReq(http.MethodGet, target, "", "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					core.Close()
					t.Fatalf("%s %s = %d retry=%q body=%q, want local unconfigured 503", tc.name, target, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
				}
			}
			core.Close()
			if !strings.Contains(buf.String(), graphread.EnvURI) {
				t.Errorf("%s logs = %s, want %s", tc.name, buf.String(), graphread.EnvURI)
			}
		}
	})
}

func TestImagesBootRefusesInvalidGraphAndSeamErrors(t *testing.T) {
	t.Parallel()

	t.Run("invalid graph config refuses boot", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(map[string]string{
			api.ImagesComputeEnvVar: "1",
			graphread.EnvURI:        "http://bad-scheme:7687",
			graphBackendEnvVar:      "neo4j",
		})
		b := &boot{}
		srv := api.NewServer("http://core.invalid", "key")
		err := applyWaveComputeLanes(srv, imagesWirerMap(), waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: newGraphReadRuntime(b, get),
		})
		if err == nil || !strings.Contains(err.Error(), api.ImagesComputeEnvVar) {
			t.Fatalf("err = %v, want refusal naming %s", err, api.ImagesComputeEnvVar)
		}
	})

	t.Run("graph open, telemetry, and mux errors refuse boot", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("seam boom")
		get := bootEnv(imagesAllOnEnv(nil))

		bOpen := &boot{}
		badGraph := newGraphReadRuntime(bOpen, get)
		badGraph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
		if err := applyWaveComputeLanes(api.NewServer("http://core.invalid", "key"), imagesWirerMap(), waveLaneBootDeps{
			Boot: bOpen, Getenv: get, APIKey: "key", Graph: badGraph,
		}); !errors.Is(err, boom) {
			t.Fatalf("graph open err = %v, want %v", err, boom)
		}

		bTel := &boot{}
		gTel, _ := findingsFakeGraphRuntime(bTel, get, &fakeGraphFactory{})
		if err := applyWaveComputeLanes(api.NewServer("http://core.invalid", "key"), imagesWirerMap(), waveLaneBootDeps{
			Boot: bTel, Getenv: get, APIKey: "key", Graph: gTel,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, boom },
		}); !errors.Is(err, boom) {
			t.Fatalf("telemetry err = %v, want %v", err, boom)
		}

		bMux := &boot{}
		t.Cleanup(func() { closePools(bMux.closers(), poolCloseTimeout, nil) })
		gMux, _ := findingsFakeGraphRuntime(bMux, get, &fakeGraphFactory{})
		deps := waveLaneBootDeps{Boot: bMux, Getenv: get, APIKey: "key", Graph: gMux}
		imagesRuntimeFor(deps).buildMux = func(func(string) string, string, coreserve.GraphQuery, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
			return nil, boom
		}
		if err := applyWaveComputeLanes(api.NewServer("http://core.invalid", "key"), imagesWirerMap(), deps); !errors.Is(err, boom) {
			t.Fatalf("mux err = %v, want %v", err, boom)
		}

		if _, err := buildImagesMux(bootEnv(nil), "key", nil, nil, nil); err == nil {
			t.Fatal("buildImagesMux(nil graph) must fail")
		}
	})
}

func TestImagesBootOnSharesGraphMuxSpanAndDirectV1Rewrite(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	get := bootEnv(imagesAllOnEnv(map[string]string{
		g2PureQueryProfileEnv:         " production ",
		"ESHU_METRICS_PROMETHEUS_URL": "http://must-stay-blocked",
	}))
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	fake := &fakeGraphFactory{rows: []map[string]any{}}
	graph, opens := findingsFakeGraphRuntime(b, get, fake)
	log, buf := bootLog()
	srv := api.NewServer(core.URL, "key")
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: graph, Log: log}

	var muxBuilds atomic.Int32
	rt := imagesRuntimeFor(deps)
	rt.buildMux = func(ge func(string) string, key string, g coreserve.GraphQuery, ins *coreserve.Instruments, l *slog.Logger) (http.Handler, error) {
		muxBuilds.Add(1)
		d := imagesMuxDeps(ge, key, g, ins, l)
		if d.DB != nil || d.Graph == nil || d.GraphDriven || d.GraphBackend != coreserve.GraphBackendNeo4j ||
			d.Profile != imagesQueryProfile || d.ScopedTokenResolver != nil || d.GovernanceAudit != nil {
			t.Errorf("CoreServeDeps invariants violated: %+v", d)
		}
		if d.Getenv("ESHU_METRICS_PROMETHEUS_URL") != "" {
			t.Error("imagesGateGetenv must return empty for all keys")
		}
		return buildImagesMux(ge, key, g, ins, l)
	}

	if err := applyWaveComputeLanes(srv, imagesWirerMap(), deps); err != nil {
		t.Fatalf("applyWaveComputeLanes(ON): %v", err)
	}
	if *opens != 1 || muxBuilds.Load() != 1 || len(b.wavePrimaryPools) != 0 {
		t.Fatalf("opens=%d muxBuilds=%d wavePrimary=%d, want 1/1/0", *opens, muxBuilds.Load(), len(b.wavePrimaryPools))
	}
	if names := closerNames(b); len(names) != 2 || names[0] != otelProvidersCloser || names[1] != graphReadPoolCloser {
		t.Fatalf("closers = %v, want [%s %s]", names, otelProvidersCloser, graphReadPoolCloser)
	}
	if !strings.Contains(buf.String(), `"msg":"wave compute lane wired"`) {
		t.Errorf("logs = %s, want wired info log", buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	thQ := "?repository_id=" + url.QueryEscape("oci-registry://ghcr.io/acme/app") + "&tag=v1"
	for _, tc := range []struct{ target, wantSub string }{
		{"/api/v0/images", `"images":[]`},
		{"/api/v0/images/tag-history" + thQ, `"tag_history":[]`},
	} {
		spanRec := &storespans.RecordingStoreSpans{}
		req := waveBootReq(http.MethodGet, tc.target, "", "Bearer key")
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), spanRec))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.wantSub) {
			t.Fatalf("GET %s = %d %q, want 200 containing %s", tc.target, rec.Code, rec.Body.String(), tc.wantSub)
		}
		spans := spanRec.Snapshot()
		if len(spans) != 1 || spans[0].System != storespans.StoreSystemNeo4j || spans[0].Name != "images graph read" {
			t.Fatalf("%s spans = %+v, want one %q neo4j span", tc.target, spans, "images graph read")
		}
	}

	// Direct invocation of the wired handler rewrites /api/v1/* to /api/v0/* (including RawPath).
	directHandler, missing, err := wireImagesWaveLane(deps)
	if err != nil || len(missing) != 0 || directHandler == nil {
		t.Fatalf("wireImagesWaveLane direct = (%v, %v, %v)", directHandler, missing, err)
	}
	for _, target := range []string{"/api/v1/images", "/api/v1/images/tag-history" + thQ} {
		req := waveBootReq(http.MethodGet, target, "", "Bearer key")
		req.URL.RawPath = req.URL.Path
		rec := httptest.NewRecorder()
		directHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("direct v1 %s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
	}

	// Verify parent-first caller-deadline policy: expired plain caller deadline answers fixed 500.
	b2 := &boot{}
	t.Cleanup(func() { closePools(b2.closers(), poolCloseTimeout, nil) })
	g2, _ := findingsFakeGraphRuntime(b2, get, &fakeGraphFactory{runErr: context.DeadlineExceeded})
	srv2 := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv2, imagesWirerMap(), waveLaneBootDeps{
		Boot: b2, Server: srv2, Getenv: get, APIKey: "key", Graph: g2,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes(deadline): %v", err)
	}
	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	dlRec := httptest.NewRecorder()
	srv2.Handler(api.DefaultV0Sunset).ServeHTTP(dlRec, waveBootReq(http.MethodGet, "/api/v0/images", "", "Bearer key").WithContext(expiredCtx))
	if dlRec.Code != http.StatusInternalServerError || !strings.Contains(dlRec.Body.String(), "container image list read failed") {
		t.Fatalf("expired plain caller deadline = %d %q, want core-parity fixed 500", dlRec.Code, dlRec.Body.String())
	}
}
