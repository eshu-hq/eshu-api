// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/infraread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const infraBootTestDSN = "postgres://infrauser:infrasecret@infrahost.invalid:5432/infradb?sslmode=disable"

func infraWaveWirerMap() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneInfraResourcesCount:     wireInfraAggregateWaveLane,
		api.WaveLaneInfraResourcesInventory: wireInfraAggregateWaveLane,
		api.WaveLaneInfraRelationships:      wireInfraGraphWaveLane,
		api.WaveLaneInfraResourcesSearch:    wireInfraGraphWaveLane,
	}
}

func TestInfraBootInitRegistersAllFourLanes(t *testing.T) {
	t.Parallel()
	for _, lane := range []api.WaveComputeLane{
		api.WaveLaneInfraResourcesCount,
		api.WaveLaneInfraResourcesInventory,
		api.WaveLaneInfraRelationships,
		api.WaveLaneInfraResourcesSearch,
	} {
		if waveLaneWirers[lane] == nil {
			t.Errorf("init() did not register waveLaneWirers[%s]", lane)
		}
	}
}

func TestInfraBootAllOffOpensNothingAndForwards(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: graphEnv(map[string]string{infraread.DSNEnv: infraBootTestDSN})}
	b := &boot{}
	graph, graphOpens := findingsFakeGraphRuntime(b, env.get, &fakeGraphFactory{})
	srv := api.NewServer(core.URL, "key")

	if err := applyWaveComputeLanes(srv, infraWaveWirerMap(), waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: env.get,
		APIKey: "key",
		Graph:  graph,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	if *graphOpens != 0 || graph.loadBuilt {
		t.Fatalf("OFF touched graph: opens=%d loadBuilt=%v", *graphOpens, graph.loadBuilt)
	}
	seenKeys := env.keys()
	if seenKeys[infraread.DSNEnv] || seenKeys[infraread.MaxConnsEnv] {
		t.Fatalf("OFF touched infra PG env vars: %v", seenKeys)
	}
	if len(b.wavePrimaryPools) != 0 || len(closerNames(b)) != 0 {
		t.Fatalf("OFF mutated boot: wavePrimaryPools=%d closers=%v", len(b.wavePrimaryPools), closerNames(b))
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v0/infra/resources/count", ""},
		{http.MethodGet, "/api/v0/infra/resources/inventory", ""},
		{http.MethodPost, "/api/v0/infra/relationships", `{"entity_id":"e1"}`},
		{http.MethodPost, "/api/v0/infra/resources/search", `{"query":"vpc"}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("OFF %s %s = %d, want 200 core forward", tc.method, tc.path, rec.Code)
		}
	}
	if hits.Load() != 4 {
		t.Fatalf("OFF core hits = %d, want 4", hits.Load())
	}
}

func TestInfraBootGraphOnlyLanesTouchZeroPostgresAndShareOneMux(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	env := &recordingEnv{vars: graphEnv(map[string]string{
		api.InfraRelationshipsComputeEnvVar:   "1",
		api.InfraResourcesSearchComputeEnvVar: "true",
		infraread.DSNEnv:                      "postgres://bad:secret@host:notaport/db",
		"ESHU_INFRA_SEARCH_KEY_READ":          "1",
	})}
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	factory := &fakeGraphFactory{}
	graph, graphOpens := findingsFakeGraphRuntime(b, env.get, factory)
	srv := api.NewServer(core.URL, "key")
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env.get, APIKey: "key", Graph: graph}

	var pgOpens, muxBuilds atomic.Int32
	rt := infraRuntimeFor(deps)
	rt.open = func(infraread.Config, infraread.OpenOptions) (*sql.DB, error) {
		pgOpens.Add(1)
		return nil, errors.New("must not open PG for #428/#429")
	}
	rt.buildMux = func(getenv func(string) string, apiKey string, db *sql.DB, q coreserve.GraphQuery, ins *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
		muxBuilds.Add(1)
		if db != nil {
			t.Errorf("graph-only mux got non-nil DB")
		}
		if q == nil {
			t.Errorf("graph-only mux got nil Graph")
		}
		return buildInfraMux(getenv, apiKey, db, q, ins, log)
	}

	if err := applyWaveComputeLanes(srv, infraWaveWirerMap(), deps); err != nil {
		t.Fatalf("applyWaveComputeLanes graph-only = %v", err)
	}
	seenKeys := env.keys()
	if pgOpens.Load() != 0 || seenKeys[infraread.DSNEnv] || seenKeys[infraread.MaxConnsEnv] {
		t.Fatalf("graph-only touched PG: opens=%d dsnTouched=%v maxTouched=%v",
			pgOpens.Load(), seenKeys[infraread.DSNEnv], seenKeys[infraread.MaxConnsEnv])
	}
	if len(b.wavePrimaryPools) != 0 || countClosersNamed(b, infraReadPoolCloser) != 0 {
		t.Fatalf("graph-only registered PG pool: wavePrimaryPools=%+v closers=%v", b.wavePrimaryPools, closerNames(b))
	}
	if *graphOpens != 1 || muxBuilds.Load() != 1 {
		t.Fatalf("graphOpens=%d muxBuilds=%d, want 1/1", *graphOpens, muxBuilds.Load())
	}
	// Real coreserve.NewCoreServeMux ran with ESHU_INFRA_SEARCH_KEY_READ=1 in env:
	// GraphDriven=false + empty Getenv must start zero fulltext.Readiness.Watch goroutines
	// and perform zero driver sessions at boot.
	factory.mu.Lock()
	bootSessions := factory.opened
	factory.mu.Unlock()
	if bootSessions != 0 {
		t.Fatalf("fulltext watcher or boot touched graph: sessions=%d, want 0", bootSessions)
	}
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	if strings.Contains(string(buf[:n]), "fulltext.(*Readiness).Watch") {
		t.Fatal("detected leaked fulltext.(*Readiness).Watch goroutine")
	}

	// Smoke a real local search request and confirm the "infra graph read" store span fires.
	var spans storespans.RecordingStoreSpans
	req := httptest.NewRequest(http.MethodPost, "/api/v0/infra/resources/search", strings.NewReader(`{"query":"vpc"}`))
	req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), &spans))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("search status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	gotSpans := spans.Snapshot()
	if len(gotSpans) == 0 || gotSpans[0].Name != infraGraphReadSpanName || gotSpans[0].System != storespans.StoreSystemNeo4j {
		t.Fatalf("spans = %+v, want %q neo4j span", gotSpans, infraGraphReadSpanName)
	}
}

func TestInfraBootAggregateLanesShareOnePoolAndMux(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	vars := graphEnv(map[string]string{
		api.InfraResourcesCountComputeEnvVar:     "1",
		api.InfraResourcesInventoryComputeEnvVar: "true",
		infraread.DSNEnv:                         infraBootTestDSN,
	})
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	graph, graphOpens := findingsFakeGraphRuntime(b, bootEnv(vars), &fakeGraphFactory{})
	srv := api.NewServer(core.URL, "key")
	log, logBuf := bootLog()
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph, Log: log}

	var openCalls, probeCalls, muxBuilds atomic.Int32
	stubDB := newCorrStubDB(t, 2)
	rt := infraRuntimeFor(deps)
	rt.open = func(cfg infraread.Config, opts infraread.OpenOptions) (*sql.DB, error) {
		openCalls.Add(1)
		if cfg.MaxConns() != infraread.DefaultMaxConns {
			t.Errorf("MaxConns = %d, want %d", cfg.MaxConns(), infraread.DefaultMaxConns)
		}
		if opts.Connector == nil || opts.OnConnectFailure == nil {
			t.Error("expected Connector and OnConnectFailure hooks")
		} else {
			_ = opts.Connector(corrStubConnector{})
		}
		return stubDB, nil
	}
	rt.probe = func(context.Context, *sql.DB) (infraread.Report, error) {
		probeCalls.Add(1)
		return infraread.Report{Verdict: infraread.VerdictCompatible}, nil
	}
	rt.buildMux = func(getenv func(string) string, apiKey string, db *sql.DB, q coreserve.GraphQuery, ins *coreserve.Instruments, l *slog.Logger) (http.Handler, error) {
		muxBuilds.Add(1)
		if db != stubDB || q == nil {
			t.Errorf("aggregate mux needs both db and graph: db=%v graph=%v", db, q)
		}
		return buildInfraMux(getenv, apiKey, db, q, ins, l)
	}

	if err := applyWaveComputeLanes(srv, infraWaveWirerMap(), deps); err != nil {
		t.Fatalf("applyWaveComputeLanes agg = %v", err)
	}
	if openCalls.Load() != 1 || probeCalls.Load() != 1 || *graphOpens != 1 || muxBuilds.Load() != 1 {
		t.Fatalf("counts open=%d probe=%d graph=%d mux=%d, want all 1",
			openCalls.Load(), probeCalls.Load(), *graphOpens, muxBuilds.Load())
	}
	if countClosersNamed(b, infraReadPoolCloser) != 1 {
		t.Fatalf("closers = %v, want 1 %s", closerNames(b), infraReadPoolCloser)
	}
	if len(b.wavePrimaryPools) != 1 || b.wavePrimaryPools[0].name != infraProbeRole || b.wavePrimaryPools[0].conns != 2 {
		t.Fatalf("wavePrimaryPools = %+v, want [{infra reader 2}]", b.wavePrimaryPools)
	}
	if !strings.Contains(logBuf.String(), `"msg":"infra reader pool configured"`) ||
		!strings.Contains(logBuf.String(), `"msg":"infra schema probe passed"`) {
		t.Errorf("logs = %s, want configured and probe passed", logBuf.String())
	}
}

func TestInfraBootDualStoreFailClosedWhenEitherStoreUnready(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		graphOn   bool
		nilGraph  bool
		dsnSet    bool
		probeRep  infraread.Report
		probeErr  error
		wantInLog string
	}{
		{"pg unset", true, false, false, infraread.Report{}, nil, infraread.DSNEnv},
		{"pg probe failed", true, false, true, infraread.Report{}, errors.New("dial refused"), "failed (reason="},
		{"pg probe absent", true, false, true, infraread.Report{Verdict: infraread.VerdictAbsent, Missing: []string{"table infra_resource_entities"}}, nil, "absent"},
		{"pg probe incompatible", true, false, true, infraread.Report{Verdict: infraread.VerdictIncompatible, Missing: []string{"schema public"}}, nil, "incompatible"},
		{"graph unset", false, false, true, infraread.Report{Verdict: infraread.VerdictCompatible}, nil, graphread.EnvURI},
		{"graph runtime nil", false, true, true, infraread.Report{Verdict: infraread.VerdictCompatible}, nil, graphread.EnvURI},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			vars := map[string]string{
				api.InfraResourcesCountComputeEnvVar:     "1",
				api.InfraResourcesInventoryComputeEnvVar: "1",
			}
			if tc.graphOn {
				vars = graphEnv(vars)
			}
			if tc.dsnSet {
				vars[infraread.DSNEnv] = infraBootTestDSN
			}
			b := &boot{}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			var graph *graphReadRuntime
			if !tc.nilGraph {
				graph, _ = findingsFakeGraphRuntime(b, bootEnv(vars), &fakeGraphFactory{})
			}
			srv := api.NewServer(core.URL, "key")
			log, buf := bootLog()
			deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph, Log: log}
			stubDB := newCorrStubDB(t, 2)
			rt := infraRuntimeFor(deps)
			rt.open = func(infraread.Config, infraread.OpenOptions) (*sql.DB, error) { return stubDB, nil }
			rt.probe = func(context.Context, *sql.DB) (infraread.Report, error) { return tc.probeRep, tc.probeErr }
			rt.buildMux = func(func(string) string, string, *sql.DB, coreserve.GraphQuery, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
				t.Fatal("buildMux must NEVER run when either PG or Graph is unready")
				return nil, nil
			}

			if err := applyWaveComputeLanes(srv, infraWaveWirerMap(), deps); err != nil {
				t.Fatalf("unexpected boot refusal: %v", err)
			}
			if !strings.Contains(buf.String(), tc.wantInLog) {
				t.Errorf("logs = %s, want %q", buf.String(), tc.wantInLog)
			}
			h := srv.Handler(api.DefaultV0Sunset)
			for _, path := range []string{"/api/v0/infra/resources/count", "/api/v0/infra/resources/inventory"} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Header.Set("Authorization", "Bearer key")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s status = %d, want fail-closed 503", path, rec.Code)
				}
			}
		})
	}
}

func TestInfraBootGraphOnlyFailClosedAndMissingKey(t *testing.T) {
	t.Parallel()

	t.Run("graph unset and nil source fail closed 503", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name      string
			nilGraph  bool
			nilSource bool
		}{
			{"unset_uri", false, false},
			{"nil_runtime", true, false},
			{"nil_source", false, true},
		} {
			core := screamingCore(t)
			vars := map[string]string{api.InfraRelationshipsComputeEnvVar: "1"}
			if tc.nilSource {
				vars = graphEnv(vars)
			}
			b := &boot{}
			var graph *graphReadRuntime
			if !tc.nilGraph {
				graph = newGraphReadRuntime(b, bootEnv(vars))
				if tc.nilSource {
					graph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, nil }
				}
			}
			srv := api.NewServer(core.URL, "key")
			if err := applyWaveComputeLanes(srv, infraWaveWirerMap(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph,
			}); err != nil {
				t.Fatalf("%s err = %v", tc.name, err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v0/infra/relationships", strings.NewReader(`{"entity_id":"e1"}`))
			req.Header.Set("Authorization", "Bearer key")
			rec := httptest.NewRecorder()
			srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s status = %d, want 503", tc.name, rec.Code)
			}
		}
	})

	t.Run("empty apiKey fails closed without opening stores", func(t *testing.T) {
		t.Parallel()
		for _, flag := range []string{api.InfraResourcesCountComputeEnvVar, api.InfraResourcesSearchComputeEnvVar} {
			b := &boot{}
			vars := graphEnv(map[string]string{flag: "1", infraread.DSNEnv: infraBootTestDSN})
			graph, opens := findingsFakeGraphRuntime(b, bootEnv(vars), &fakeGraphFactory{})
			srv := api.NewServer("http://core.invalid", "")
			log, buf := bootLog()
			if err := applyWaveComputeLanes(srv, infraWaveWirerMap(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "", Graph: graph, Log: log,
			}); err != nil {
				t.Fatalf("%s empty key err = %v", flag, err)
			}
			if *opens != 0 || len(b.wavePrimaryPools) != 0 {
				t.Fatalf("%s empty key opened stores: graph=%d pg=%d", flag, *opens, len(b.wavePrimaryPools))
			}
			if !strings.Contains(buf.String(), "enforcement source (shared key)") {
				t.Errorf("%s logs = %s, want enforcement source missing", flag, buf.String())
			}
		}
	})
}

func TestInfraBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("invalid query profile refuses boot on both aggregate and graph lanes", func(t *testing.T) {
		t.Parallel()
		for _, flag := range []string{api.InfraResourcesCountComputeEnvVar, api.InfraResourcesSearchComputeEnvVar} {
			vars := graphEnv(map[string]string{flag: "1", g2PureQueryProfileEnv: "local"})
			srv := api.NewServer("http://core.invalid", "key")
			err := applyWaveComputeLanes(srv, infraWaveWirerMap(), waveLaneBootDeps{
				Boot: &boot{}, Server: srv, Getenv: bootEnv(vars), APIKey: "key",
			})
			if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
				t.Fatalf("%s invalid profile err = %v, want profile refusal", flag, err)
			}
		}
	})

	t.Run("invalid DSN refuses boot without leaking secret", func(t *testing.T) {
		t.Parallel()
		vars := graphEnv(map[string]string{
			api.InfraResourcesCountComputeEnvVar: "1",
			infraread.DSNEnv:                     "postgres://infrauser:infrasecret@infrahost.invalid:notaport/infradb",
		})
		srv := api.NewServer("http://core.invalid", "key")
		err := applyWaveComputeLanes(srv, infraWaveWirerMap(), waveLaneBootDeps{
			Boot: &boot{}, Server: srv, Getenv: bootEnv(vars), APIKey: "key",
		})
		if err == nil || strings.Contains(err.Error(), "infrasecret") || !strings.Contains(err.Error(), infraread.DSNEnv) {
			t.Fatalf("invalid DSN err = %v, want redacted refusal", err)
		}
	})

	t.Run("primary-line budget overflow refuses before opening pool", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			wavePrimaryPools: []primaryLineTerm{{name: "prior", conns: poolbudget.PrimaryPerReplicaShare()}},
		}
		vars := graphEnv(map[string]string{
			api.InfraResourcesCountComputeEnvVar: "1",
			infraread.DSNEnv:                     infraBootTestDSN,
		})
		graph, _ := findingsFakeGraphRuntime(b, bootEnv(vars), &fakeGraphFactory{})
		srv := api.NewServer("http://core.invalid", "key")
		deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph}
		var pgOpens atomic.Int32
		infraRuntimeFor(deps).open = func(infraread.Config, infraread.OpenOptions) (*sql.DB, error) {
			pgOpens.Add(1)
			return nil, nil
		}
		err := applyWaveComputeLanes(srv, infraWaveWirerMap(), deps)
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") || pgOpens.Load() != 0 {
			t.Fatalf("overflow = (%v, opens=%d), want budget refusal with 0 opens", err, pgOpens.Load())
		}
	})

	t.Run("telemetry, open, and invalid graph errors refuse boot", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("boom")

		// Telemetry failure on graph-only lane.
		b1 := &boot{}
		vars1 := graphEnv(map[string]string{api.InfraRelationshipsComputeEnvVar: "1"})
		g1, _ := findingsFakeGraphRuntime(b1, bootEnv(vars1), &fakeGraphFactory{})
		err := applyWaveComputeLanes(api.NewServer("http://core.invalid", "key"), infraWaveWirerMap(), waveLaneBootDeps{
			Boot: b1, Getenv: bootEnv(vars1), APIKey: "key", Graph: g1,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, boom },
		})
		if !errors.Is(err, boom) {
			t.Fatalf("graph telemetry err = %v, want %v", err, boom)
		}

		// PG open failure on aggregate lane.
		b2 := &boot{}
		t.Cleanup(func() { closePools(b2.closers(), poolCloseTimeout, nil) })
		vars2 := graphEnv(map[string]string{api.InfraResourcesCountComputeEnvVar: "1", infraread.DSNEnv: infraBootTestDSN})
		g2, _ := findingsFakeGraphRuntime(b2, bootEnv(vars2), &fakeGraphFactory{})
		deps2 := waveLaneBootDeps{Boot: b2, Getenv: bootEnv(vars2), APIKey: "key", Graph: g2}
		infraRuntimeFor(deps2).open = func(infraread.Config, infraread.OpenOptions) (*sql.DB, error) { return nil, boom }
		if err := applyWaveComputeLanes(api.NewServer("http://core.invalid", "key"), infraWaveWirerMap(), deps2); !errors.Is(err, boom) {
			t.Fatalf("agg open err = %v, want %v", err, boom)
		}

		// Invalid graph config refuses boot.
		b3 := &boot{}
		vars3 := map[string]string{
			api.InfraResourcesSearchComputeEnvVar: "1",
			graphread.EnvURI:                      "bolt://127.0.0.1:7687",
		}
		g3 := newGraphReadRuntime(b3, bootEnv(vars3))
		if err := applyWaveComputeLanes(api.NewServer("http://core.invalid", "key"), infraWaveWirerMap(), waveLaneBootDeps{
			Boot: b3, Getenv: bootEnv(vars3), APIKey: "key", Graph: g3,
		}); err == nil {
			t.Fatal("invalid graph config must refuse boot")
		}
	})
}

func TestInfraMuxDepsPinsGraphDrivenFalseAndEmptyGetenv(t *testing.T) {
	t.Parallel()
	d := infraMuxDeps(func(string) string { return "1" }, "key", nil, nil, nil, nil)
	if d.GraphDriven {
		t.Fatal("GraphDriven must be false")
	}
	if d.GraphBackend != coreserve.GraphBackendNeo4j {
		t.Fatalf("GraphBackend = %q, want neo4j", d.GraphBackend)
	}
	if d.Profile != coreserve.QueryProfile("production") {
		t.Fatalf("Profile = %q, want production", d.Profile)
	}
	if d.ScopedTokenResolver != nil || d.GovernanceAudit != nil {
		t.Fatal("ScopedTokenResolver and GovernanceAudit must be nil")
	}
	if d.Getenv("ESHU_INFRA_SEARCH_KEY_READ") != "" || d.Getenv("ANY_KEY") != "" {
		t.Fatal("Getenv allowlist must return empty string for every key")
	}
}
