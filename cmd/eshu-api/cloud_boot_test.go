// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/cloudread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const cloudBootTestDSN = "postgres://clouduser:cloudsecret@cloudhost.invalid:5432/clouddb?sslmode=disable"

var cloudWaveLanes = []api.WaveComputeLane{
	api.WaveLaneCloudInventory,
	api.WaveLaneCloudResources,
	api.WaveLaneCloudSSMHostInventory,
	api.WaveLaneCloudRuntimeDrift,
}

func cloudWirerMap() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneCloudInventory:        wireCloudInventoryWaveLane,
		api.WaveLaneCloudResources:        wireCloudResourcesWaveLane,
		api.WaveLaneCloudSSMHostInventory: wireCloudSSMHostInventoryWaveLane,
		api.WaveLaneCloudRuntimeDrift:     wireCloudRuntimeDriftWaveLane,
	}
}

func cloudAllOnEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	delete(vars, api.DeltaUnionComputeEnvVar)
	vars[api.CloudInventoryComputeEnvVar] = "1"
	vars[api.CloudResourcesComputeEnvVar] = "true"
	vars[api.CloudSSMHostInventoryComputeEnvVar] = "1"
	vars[api.CloudRuntimeDriftComputeEnvVar] = "true"
	vars[cloudread.DSNEnv] = cloudBootTestDSN
	return vars
}

func TestCloudWaveWirersRegistered(t *testing.T) {
	t.Parallel()
	for _, lane := range cloudWaveLanes {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("waveLaneWirers[%s] is nil, want registered via init()", lane)
		}
	}
}

func TestCloudBootOffOpensNothing(t *testing.T) {
	t.Parallel()
	vars := cloudAllOnEnv(nil)
	for _, lane := range cloudWaveLanes {
		vars[api.WaveComputeEnvVar(lane)] = ""
	}
	env := &recordingEnv{vars: vars}
	b := &boot{}
	graph := newGraphReadRuntime(b, env.get)
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyWaveComputeLanes(srv, cloudWirerMap(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key", Graph: graph,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes(OFF): %v", err)
	}
	if graph.loadBuilt || graph.source != nil || len(b.wavePrimaryPools) != 0 || len(b.pools) != 0 {
		t.Fatalf("OFF touched stores: loadBuilt=%v graph=%v pools=%d wavePrimary=%d",
			graph.loadBuilt, graph.source != nil, len(b.pools), len(b.wavePrimaryPools))
	}
	for k := range env.keys() {
		if k == cloudread.DSNEnv || k == graphread.EnvURI {
			t.Errorf("OFF read backend env %q", k)
		}
	}
}

func TestCloudBootSharesOnePoolAcrossAllFourFlags(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	srv := api.NewServer(core.URL, "key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	env := bootEnv(cloudAllOnEnv(nil))
	graph := newGraphReadRuntime(b, env)
	log, buf := bootLog()
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Graph: graph, Log: log}

	var openCalls, probeCalls, muxCalls atomic.Int32
	stubDB := newCorrStubDB(t, 2)
	local := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"path":"`+r.URL.Path+`"}`)
	})

	rt := cloudRuntimeFor(deps)
	rt.open = func(cfg cloudread.Config, opts cloudread.OpenOptions) (*sql.DB, error) {
		openCalls.Add(1)
		if cfg.MaxConns() != cloudread.DefaultMaxConns {
			t.Errorf("MaxConns = %d, want %d", cfg.MaxConns(), cloudread.DefaultMaxConns)
		}
		if opts.Connector == nil || opts.OnConnectFailure == nil {
			t.Error("expected Connector and OnConnectFailure hooks")
		} else {
			_ = opts.Connector(corrStubConnector{})
		}
		return stubDB, nil
	}
	rt.probe = func(context.Context, *sql.DB) (cloudread.Report, error) {
		probeCalls.Add(1)
		return cloudread.Report{Verdict: cloudread.VerdictCompatible}, nil
	}
	rt.buildMux = func(mode cloudLaneMode, _ func(string) string, _ string, db *sql.DB, g coreserve.GraphQuery, ins *coreserve.Instruments, _ *slog.Logger) (http.Handler, error) {
		muxCalls.Add(1)
		if db != stubDB || ins == nil {
			t.Errorf("mode %d: expected stubDB and instruments", mode)
		}
		if mode == cloudModePGOnly && g != nil {
			t.Errorf("PG-only mode received non-nil graph %v", g)
		}
		if mode != cloudModePGOnly && g == nil {
			t.Errorf("dual-store mode %d received nil graph", mode)
		}
		return local, nil
	}

	if err := applyWaveComputeLanes(srv, cloudWirerMap(), deps); err != nil {
		t.Fatalf("applyWaveComputeLanes: %v", err)
	}
	// 1 pool open, 1 probe, 3 distinct modes (#202/#370 share pgOnly, #203 dual, #204 dualSSM).
	if openCalls.Load() != 1 || probeCalls.Load() != 1 || muxCalls.Load() != 3 {
		t.Fatalf("calls open=%d probe=%d mux=%d, want 1/1/3", openCalls.Load(), probeCalls.Load(), muxCalls.Load())
	}
	if got := countClosersNamed(b, cloudReadPoolCloser); got != 1 {
		t.Fatalf("cloud_read_pool closers = %d, want 1", got)
	}
	if got := countClosersNamed(b, graphReadPoolCloser); got != 1 {
		t.Fatalf("graph_read closers = %d, want 1", got)
	}
	if len(b.wavePrimaryPools) != 1 || b.wavePrimaryPools[0].name != cloudProbeRole || b.wavePrimaryPools[0].conns != 2 {
		t.Fatalf("wavePrimaryPools = %+v, want [{cloud reader 2}]", b.wavePrimaryPools)
	}
	if !strings.Contains(buf.String(), `"msg":"cloud reader pool configured"`) ||
		!strings.Contains(buf.String(), `"msg":"cloud schema probe passed"`) {
		t.Errorf("logs = %s, want pool configured and probe passed", buf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v0/cloud/inventory", ""},
		{http.MethodGet, "/api/v0/cloud/resources", ""},
		{http.MethodGet, "/api/v0/cloud/ssm-host-inventory", ""},
		{http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"s1"}`},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.path) {
			t.Fatalf("%s %s = %d %q, want 200 local", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestCloudBootInvalidProfileRefusesBoot(t *testing.T) {
	t.Parallel()
	for _, lane := range cloudWaveLanes {
		t.Run(string(lane), func(t *testing.T) {
			t.Parallel()
			env := bootEnv(map[string]string{
				api.WaveComputeEnvVar(lane): "1",
				g2PureQueryProfileEnv:       "local_lightweight",
			})
			srv := api.NewServer("http://core.invalid", "key")
			err := applyWaveComputeLanes(srv, cloudWirerMap(), waveLaneBootDeps{
				Boot: &boot{}, Server: srv, Getenv: env, APIKey: "key",
			})
			if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
				t.Fatalf("%s invalid profile err = %v, want %s refusal", lane, err, g2PureQueryProfileEnv)
			}
		})
	}
}

func TestCloudBootFailClosedReadinessGuards(t *testing.T) {
	t.Parallel()

	t.Run("missing apiKey fails closed without opening stores", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		defer core.Close()
		b := &boot{}
		env := bootEnv(cloudAllOnEnv(nil))
		graph := newGraphReadRuntime(b, env)
		srv := api.NewServer(core.URL, "")
		if err := applyWaveComputeLanes(srv, cloudWirerMap(), waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: env, APIKey: "", Graph: graph,
		}); err != nil {
			t.Fatalf("missing apiKey must not refuse boot: %v", err)
		}
		if graph.loadBuilt || len(b.pools) != 0 {
			t.Fatalf("missing apiKey touched stores: graph=%v pools=%d", graph.loadBuilt, len(b.pools))
		}
	})

	t.Run("missing DSN fails closed 503 across all 4 routes with zero panics or core hits", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		defer core.Close()
		b := &boot{}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		vars := cloudAllOnEnv(nil)
		delete(vars, cloudread.DSNEnv)
		env := bootEnv(vars)
		graph := newGraphReadRuntime(b, env)
		srv := api.NewServer(core.URL, "key")
		if err := applyWaveComputeLanes(srv, cloudWirerMap(), waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: env, APIKey: "key", Graph: graph,
		}); err != nil {
			t.Fatalf("missing DSN must not refuse boot: %v", err)
		}
		h := srv.Handler(api.DefaultV0Sunset)
		for _, tc := range []struct{ method, path, body string }{
			{http.MethodGet, "/api/v0/cloud/inventory", ""},
			{http.MethodGet, "/api/v0/cloud/resources", ""},
			{http.MethodGet, "/api/v0/cloud/ssm-host-inventory", ""},
			{http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"s1"}`},
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s %s = %d %q, want fail-closed 503", tc.method, tc.path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("missing graph fails closed #203 and #204 while #202 and #370 serve locally", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		defer core.Close()
		srv := api.NewServer(core.URL, "key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

		vars := map[string]string{
			api.CloudInventoryComputeEnvVar:        "1",
			api.CloudResourcesComputeEnvVar:        "1",
			api.CloudSSMHostInventoryComputeEnvVar: "1",
			api.CloudRuntimeDriftComputeEnvVar:     "1",
			cloudread.DSNEnv:                       cloudBootTestDSN,
		}
		env := bootEnv(vars)
		graph := newGraphReadRuntime(b, env)
		deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Graph: graph}
		rt := cloudRuntimeFor(deps)
		rt.open = func(cloudread.Config, cloudread.OpenOptions) (*sql.DB, error) { return newCorrStubDB(t, 2), nil }
		rt.probe = func(context.Context, *sql.DB) (cloudread.Report, error) {
			return cloudread.Report{Verdict: cloudread.VerdictCompatible}, nil
		}
		rt.buildMux = func(mode cloudLaneMode, _ func(string) string, _ string, _ *sql.DB, _ coreserve.GraphQuery, _ *coreserve.Instruments, _ *slog.Logger) (http.Handler, error) {
			if mode != cloudModePGOnly {
				t.Fatalf("dual-store mode %d built mux despite missing graph", mode)
			}
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }), nil
		}

		if err := applyWaveComputeLanes(srv, cloudWirerMap(), deps); err != nil {
			t.Fatalf("missing graph must not refuse boot: %v", err)
		}
		h := srv.Handler(api.DefaultV0Sunset)
		for _, tc := range []struct {
			method, path, body string
			want               int
		}{
			{http.MethodGet, "/api/v0/cloud/inventory", "", http.StatusOK},
			{http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"s1"}`, http.StatusOK},
			{http.MethodGet, "/api/v0/cloud/resources", "", http.StatusServiceUnavailable},
			{http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", http.StatusServiceUnavailable},
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
			if rec.Code != tc.want {
				t.Fatalf("%s %s = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
			}
		}
	})

	t.Run("probe failure, absent, and incompatible fail closed without refusing boot", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			report  cloudread.Report
			err     error
			wantSub string
		}{
			{"probe_err", cloudread.Report{}, errors.New("dial tcp refused"), "failed (reason="},
			{"absent", cloudread.Report{Verdict: cloudread.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)"},
			{"incompatible", cloudread.Report{Verdict: cloudread.VerdictIncompatible, Missing: []string{"schema public"}}, nil, "incompatible (missing: schema public)"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				log, buf := bootLog()
				deps := waveLaneBootDeps{
					Boot:   b,
					Getenv: bootEnv(map[string]string{cloudread.DSNEnv: cloudBootTestDSN}),
					APIKey: "key",
					Log:    log,
				}
				rt := cloudRuntimeFor(deps)
				rt.open = func(cloudread.Config, cloudread.OpenOptions) (*sql.DB, error) { return newCorrStubDB(t, 2), nil }
				rt.probe = func(context.Context, *sql.DB) (cloudread.Report, error) { return tc.report, tc.err }
				h, missing, err := wireCloudInventoryWaveLane(deps)
				if err != nil || h != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.wantSub) {
					t.Fatalf("%s = (%v, %v, %v), want missing containing %q", tc.name, h, missing, err, tc.wantSub)
				}
				if !strings.Contains(buf.String(), `"level":"WARN"`) {
					t.Errorf("%s logs = %s, want WARN", tc.name, buf.String())
				}
			})
		}
	})
}

func TestCloudBootRefusalsAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("primary-line overflow refuses before opening pool", func(t *testing.T) {
		t.Parallel()
		b := &boot{wavePrimaryPools: []primaryLineTerm{{name: "prior", conns: poolbudget.PrimaryPerReplicaShare()}}}
		deps := waveLaneBootDeps{Boot: b, Getenv: bootEnv(map[string]string{cloudread.DSNEnv: cloudBootTestDSN}), APIKey: "key"}
		var opened atomic.Int32
		rt := cloudRuntimeFor(deps)
		rt.open = func(cloudread.Config, cloudread.OpenOptions) (*sql.DB, error) { opened.Add(1); return nil, nil }
		if _, _, err := wireCloudInventoryWaveLane(deps); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") || opened.Load() != 0 {
			t.Fatalf("overflow = (%v, opened=%d), want budget refusal with 0 opens", err, opened.Load())
		}
	})

	t.Run("invalid config and seam errors refuse boot", func(t *testing.T) {
		t.Parallel()
		dsnEnv := bootEnv(map[string]string{cloudread.DSNEnv: cloudBootTestDSN})
		if _, _, err := wireCloudInventoryWaveLane(waveLaneBootDeps{
			Getenv: bootEnv(map[string]string{cloudread.DSNEnv: "postgres://u:secret@h:notaport/db"}), APIKey: "key",
		}); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("invalid DSN err = %v, want redacted refusal", err)
		}

		badGraphEnv := bootEnv(graphEnv(map[string]string{graphread.EnvURI: ":::bogus:::"}))
		if _, _, err := wireCloudResourcesWaveLane(waveLaneBootDeps{
			Boot: &boot{}, Getenv: badGraphEnv, APIKey: "key", Graph: newGraphReadRuntime(&boot{}, badGraphEnv),
		}); err == nil {
			t.Fatal("invalid graph URI must refuse boot")
		}

		boom := errors.New("boom")
		gEnv := bootEnv(graphEnv(nil))
		badOpenGraph := newGraphReadRuntime(&boot{}, gEnv)
		badOpenGraph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
		if _, _, err := wireCloudResourcesWaveLane(waveLaneBootDeps{
			Boot: &boot{}, Getenv: gEnv, APIKey: "key", Graph: badOpenGraph,
		}); !errors.Is(err, boom) {
			t.Fatalf("graph open err = %v, want %v", err, boom)
		}

		if _, _, err := wireCloudInventoryWaveLane(waveLaneBootDeps{
			Boot: &boot{}, Getenv: dsnEnv, APIKey: "key",
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, boom },
		}); !errors.Is(err, boom) {
			t.Fatalf("telemetry err = %v, want %v", err, boom)
		}

		openDeps := waveLaneBootDeps{Boot: &boot{}, Getenv: dsnEnv, APIKey: "key"}
		cloudRuntimeFor(openDeps).open = func(cloudread.Config, cloudread.OpenOptions) (*sql.DB, error) { return nil, boom }
		if _, _, err := wireCloudInventoryWaveLane(openDeps); !errors.Is(err, boom) {
			t.Fatalf("open err = %v, want %v", err, boom)
		}

		bMux := &boot{}
		t.Cleanup(func() { closePools(bMux.closers(), poolCloseTimeout, nil) })
		muxDeps := waveLaneBootDeps{Boot: bMux, Getenv: dsnEnv, APIKey: "key"}
		muxRT := cloudRuntimeFor(muxDeps)
		muxRT.open = func(cloudread.Config, cloudread.OpenOptions) (*sql.DB, error) { return newCorrStubDB(t, 2), nil }
		muxRT.probe = func(context.Context, *sql.DB) (cloudread.Report, error) {
			return cloudread.Report{Verdict: cloudread.VerdictCompatible}, nil
		}
		muxRT.buildMux = func(cloudLaneMode, func(string) string, string, *sql.DB, coreserve.GraphQuery, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
			return nil, boom
		}
		if _, _, err := wireCloudInventoryWaveLane(muxDeps); !errors.Is(err, boom) {
			t.Fatalf("mux err = %v, want %v", err, boom)
		}
	})
}

func TestCloudMuxDepsAndSSMBoundsAllowlist(t *testing.T) {
	t.Parallel()

	stubDB := newCorrStubDB(t, 2)
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	src, err := newGraphReadRuntime(b, bootEnv(graphEnv(nil))).open()
	if err != nil {
		t.Fatalf("open graph source: %v", err)
	}
	runner := src.QueryRunner().WithCoreCallerDeadline().WithSpanName(cloudGraphSpanName)

	// Defense-in-depth refusals on nil stores.
	if _, err := buildCloudMux(cloudModePGOnly, bootEnv(nil), "key", nil, nil, nil, nil); err == nil {
		t.Fatal("buildCloudMux(nil db) must fail")
	}
	if _, err := buildCloudMux(cloudModeDual, bootEnv(nil), "key", stubDB, nil, nil, nil); err == nil {
		t.Fatal("buildCloudMux(dual, nil graph) must fail")
	}

	// Verify CoreServeDeps invariants and strict Getenv allowlists.
	allVars := bootEnv(map[string]string{
		cloudSSMMaxCaptureAgeEnv:              "24h",
		cloudSSMMaxCrossTypeSkewEnv:           "15m",
		cloudSSMMaxPlatformObsAgeEnv:          "48h",
		"ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER": "should-never-pass",
		"ESHU_METRICS_PROMETHEUS_URL":         "http://should-never-pass",
	})
	pgDeps := cloudMuxDeps(cloudModePGOnly, allVars, "key", stubDB, runner, nil, nil)
	if pgDeps.Graph != nil || pgDeps.GraphDriven || pgDeps.GraphBackend != cloudGraphBackend ||
		pgDeps.Profile != cloudQueryProfile || pgDeps.ScopedTokenResolver != nil || pgDeps.GovernanceAudit != nil {
		t.Fatalf("pgDeps invariants violated: %+v", pgDeps)
	}
	if pgDeps.Getenv(cloudSSMMaxCaptureAgeEnv) != "" || pgDeps.Getenv("ESHU_METRICS_PROMETHEUS_URL") != "" {
		t.Error("PG-only mode Getenv must block all env vars")
	}

	ssmDeps := cloudMuxDeps(cloudModeDualSSM, allVars, "key", stubDB, runner, nil, nil)
	if ssmDeps.Graph == nil || ssmDeps.GraphDriven {
		t.Fatalf("ssmDeps graph=%v graphDriven=%v, want non-nil and false", ssmDeps.Graph != nil, ssmDeps.GraphDriven)
	}
	if ssmDeps.Getenv(cloudSSMMaxCaptureAgeEnv) != "24h" ||
		ssmDeps.Getenv(cloudSSMMaxCrossTypeSkewEnv) != "15m" ||
		ssmDeps.Getenv(cloudSSMMaxPlatformObsAgeEnv) != "48h" {
		t.Error("SSM mode Getenv must forward all 3 SSM host bound env vars")
	}
	if ssmDeps.Getenv("ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER") != "" || ssmDeps.Getenv("ESHU_METRICS_PROMETHEUS_URL") != "" {
		t.Error("SSM mode Getenv must block unrelated env vars")
	}
	if cloudSSMGateGetenv(nil)(cloudSSMMaxCaptureAgeEnv) != "" {
		t.Error("cloudSSMGateGetenv(nil) must return empty string")
	}

	// Real coreserve mux #204 SSM bounds parity: unset -> 503 read_model_unavailable;
	// set -> bounds pass validation and proceed past the bounds check (hitting
	// query/validation instead of 503 read_model_unavailable).
	unsetMux, err := buildCloudMux(cloudModeDualSSM, bootEnv(nil), "key", stubDB, runner, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildCloudMux(unset SSM): %v", err)
	}
	recUnset := httptest.NewRecorder()
	unsetMux.ServeHTTP(recUnset, waveBootReq(http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", "Bearer key"))
	if recUnset.Code != http.StatusServiceUnavailable || !strings.Contains(recUnset.Body.String(), "freshness bounds are not configured") {
		t.Fatalf("unset SSM bounds (plain) = %d %q, want 503 freshness bounds message", recUnset.Code, recUnset.Body.String())
	}
	recUnsetEnv := httptest.NewRecorder()
	envReq := waveBootReq(http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", "Bearer key")
	envReq.Header.Set("Accept", api.EnvelopeMIME)
	unsetMux.ServeHTTP(recUnsetEnv, envReq)
	if recUnsetEnv.Code != http.StatusServiceUnavailable || !strings.Contains(recUnsetEnv.Body.String(), "read_model_unavailable") {
		t.Fatalf("unset SSM bounds (envelope) = %d %q, want 503 read_model_unavailable", recUnsetEnv.Code, recUnsetEnv.Body.String())
	}

	setMux, err := buildCloudMux(cloudModeDualSSM, allVars, "key", stubDB, runner, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildCloudMux(set SSM): %v", err)
	}
	recSet := httptest.NewRecorder()
	// Invalid status filter proves bounds validation passed and handler reached request validation (400).
	setMux.ServeHTTP(recSet, waveBootReq(http.MethodGet, "/api/v0/cloud/ssm-host-inventory?status=bogus", "", "Bearer key"))
	if recSet.Code != http.StatusBadRequest {
		t.Fatalf("set SSM bounds with bogus status = %d %q, want 400 (proving bounds passed)", recSet.Code, recSet.Body.String())
	}
}
