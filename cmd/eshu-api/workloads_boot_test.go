// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
)

type workloadsBootRoute struct {
	lane   api.WaveComputeLane
	method string
	path   string
}

var workloadsBootRoutes = []workloadsBootRoute{
	{api.WaveLaneWorkloadsContext, http.MethodGet, "/api/v0/workloads/workload:repo-pay:payments/context"},
	{api.WaveLaneWorkloadsStory, http.MethodGet, "/api/v0/workloads/workload:repo-pay:payments/story"},
}

func workloadsWirerMap() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneWorkloadsContext: wireWorkloadsContextWaveLane,
		api.WaveLaneWorkloadsStory:   wireWorkloadsStoryWaveLane,
	}
}

func workloadsAllOnEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	delete(vars, api.DeltaUnionComputeEnvVar)
	vars[api.WorkloadsContextComputeEnvVar] = "1"
	vars[api.WorkloadsStoryComputeEnvVar] = "true"
	vars[servicesread.DSNEnv] = servicesReaderDSN
	return vars
}

func clearWorkloadsBinaryEnv(t *testing.T) {
	t.Helper()
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	for _, k := range []string{
		api.ServicesComputeEnvVar, "ESHU_API_ADMIN_READ_DSN", "ESHU_API_AUTH_READ_DSN",
		g2PureQueryProfileEnv, servicesread.DSNEnv, servicesread.MaxConnsEnv,
		graphBackendEnvVar, graphread.EnvURI, graphread.EnvUsername, graphread.EnvPassword,
	} {
		t.Setenv(k, "")
	}
}

type workloadsBootGraphFake struct{}

func (workloadsBootGraphFake) NewReadSession(context.Context) graphread.Session {
	return workloadsBootGraphSession{}
}
func (workloadsBootGraphFake) Close(context.Context) error { return nil }

type workloadsBootGraphSession struct{}

func (workloadsBootGraphSession) Close(context.Context) error { return nil }
func (workloadsBootGraphSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	wid, _ := params["workload_id"].(string)
	svc, _ := params["service_name"].(string)
	switch {
	case strings.Contains(cypher, "collect(DISTINCT dr.id) as defining"):
		if wid == "payments" || svc == "payments" {
			return []map[string]any{{"id": "workload:repo-pay:payments", "name": "payments", "kind": "service", "repo_id": "repo-pay", "defining": []any{"repo-pay"}}}, nil
		}
	case strings.Contains(cypher, "MATCH (w:Workload {id: $workload_id})<-[:DEFINES]-(r:Repository)"):
		if wid == "workload:repo-pay:payments" {
			return []map[string]any{{"repo_id": "repo-pay", "repo_name": "payments-repo"}}, nil
		}
	case strings.Contains(cypher, "MATCH (w:Workload)"):
		if wid == "workload:repo-pay:payments" || svc == "payments" {
			return []map[string]any{{"id": "workload:repo-pay:payments", "name": "payments", "kind": "service", "repo_id": "repo-pay"}}, nil
		}
	}
	return nil, nil
}

type workloadsBootPGConnector struct{}

func (workloadsBootPGConnector) Connect(context.Context) (driver.Conn, error) {
	return workloadsBootPGConn{}, nil
}
func (workloadsBootPGConnector) Driver() driver.Driver { return workloadsBootPGDriver{} }

type workloadsBootPGDriver struct{}

func (workloadsBootPGDriver) Open(string) (driver.Conn, error) { return workloadsBootPGConn{}, nil }

type workloadsBootPGConn struct{}

func (workloadsBootPGConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (workloadsBootPGConn) Close() error                        { return nil }
func (workloadsBootPGConn) Begin() (driver.Tx, error)           { return workloadsBootPGTx{}, nil }
func (workloadsBootPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return workloadsBootPGTx{}, nil
}
func (workloadsBootPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (workloadsBootPGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	return &workloadsBootRows{isBool: strings.Contains(query, "SELECT EXISTS")}, nil
}

type workloadsBootPGTx struct{}

func (workloadsBootPGTx) Commit() error   { return nil }
func (workloadsBootPGTx) Rollback() error { return nil }

type workloadsBootRows struct{ isBool, done bool }

func (r workloadsBootRows) Columns() []string {
	if r.isBool {
		return []string{"exists"}
	}
	return []string{"col"}
}
func (workloadsBootRows) Close() error { return nil }
func (r *workloadsBootRows) Next(dest []driver.Value) error {
	if !r.isBool || r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = false
	return nil
}

func newWorkloadsBootPGDB(t *testing.T, maxConns int) *sql.DB {
	t.Helper()
	db := sql.OpenDB(workloadsBootPGConnector{})
	db.SetMaxOpenConns(maxConns)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func testGraphOpen(cfg graphread.Config) (*graphread.Source, error) {
	return graphread.NewSource(workloadsBootGraphFake{}, cfg)
}

func setupWorkloadsTestDeps(t *testing.T, coreURL string, env func(string) string, log *slog.Logger) (*api.Server, *boot, *servicesReaderRuntime, *graphReadRuntime, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	srv := api.NewServer(coreURL, "key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	var opens, probes atomic.Int32
	svcRT := newServicesReaderRuntime(b, srv, env, log)
	svcRT.open = func(cfg servicesread.Config, _ servicesread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return newWorkloadsBootPGDB(t, cfg.MaxConns()), nil
	}
	svcRT.probe = func(context.Context, *sql.DB) (servicesread.Report, error) {
		probes.Add(1)
		return servicesread.Report{Verdict: servicesread.VerdictCompatible}, nil
	}
	b.servicesReader = svcRT
	graph := newGraphReadRuntime(b, env)
	graph.openSource = testGraphOpen
	return srv, b, svcRT, graph, &opens, &probes
}

func TestWorkloadsInitRegistersWaveLanes(t *testing.T) {
	t.Parallel()
	for _, rt := range workloadsBootRoutes {
		if waveLaneWirers[rt.lane] == nil {
			t.Fatalf("waveLaneWirers[%s] is nil, want registered via init()", rt.lane)
		}
	}
}

func TestWorkloadsBootOffReadsOnlyFlags(t *testing.T) {
	t.Parallel()
	core, hits := countingCore(t)
	vars := workloadsAllOnEnv(nil)
	vars[api.WorkloadsContextComputeEnvVar] = ""
	vars[api.WorkloadsStoryComputeEnvVar] = ""
	vars[servicesread.DSNEnv] = ":::bogus:::"
	env := &recordingEnv{vars: vars}

	srv, b, _, graph, _, _ := setupWorkloadsTestDeps(t, core.URL, env.get, slog.New(slog.DiscardHandler))
	if err := applyWaveComputeLanes(srv, workloadsWirerMap(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key", Graph: graph,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	if b.servicesReader.built || graph.loadBuilt || len(b.pools) != 0 {
		t.Fatalf("OFF touched stores: svcBuilt=%v graphBuilt=%v pools=%d", b.servicesReader.built, graph.loadBuilt, len(b.pools))
	}
	for k := range env.keys() {
		if k == servicesread.DSNEnv || k == graphread.EnvURI || k == g2PureQueryProfileEnv {
			t.Errorf("OFF read %q; only flags may be read", k)
		}
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, rt := range workloadsBootRoutes {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(rt.method, rt.path, "", "Bearer key"))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Fatalf("OFF %s = %d %q, want 200 core forward", rt.path, rec.Code, rec.Body.String())
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("OFF core hits = %d, want 2", hits.Load())
	}
}

func TestWorkloadsBootStrictDualStoreFailClosed503(t *testing.T) {
	t.Parallel()

	t.Run("missing apiKey fails closed without opening stores", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		defer core.Close()
		env := bootEnv(workloadsAllOnEnv(nil))
		_, b, _, graph, _, _ := setupWorkloadsTestDeps(t, core.URL, env, nil)
		srv := api.NewServer(core.URL, "")
		if err := applyWaveComputeLanes(srv, workloadsWirerMap(), waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: env, APIKey: "", Graph: graph,
		}); err != nil {
			t.Fatalf("empty APIKey must not refuse boot: %v", err)
		}
		if b.servicesReader.built || graph.loadBuilt || len(b.pools) != 0 {
			t.Fatalf("empty APIKey touched stores: svc=%v graph=%v pools=%d", b.servicesReader.built, graph.loadBuilt, len(b.pools))
		}
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, workloadsBootRoutes[0].path, "", "Bearer key"))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("empty APIKey request = %d, want 401", rec.Code)
		}
	})

	for _, tc := range []struct {
		name                string
		graphReady, dbReady bool
	}{
		{"graph unready + DB ready", false, true},
		{"graph ready + DB unready", true, false},
		{"both unready", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()

			vars := map[string]string{
				api.WorkloadsContextComputeEnvVar: "1",
				api.WorkloadsStoryComputeEnvVar:   "1",
			}
			if tc.graphReady {
				for k, v := range graphEnv(nil) {
					if k != api.DeltaUnionComputeEnvVar {
						vars[k] = v
					}
				}
			}
			if tc.dbReady {
				vars[servicesread.DSNEnv] = servicesReaderDSN
			}
			log, buf := bootLog()
			srv, b, _, graph, _, _ := setupWorkloadsTestDeps(t, core.URL, bootEnv(vars), log)
			if err := applyWaveComputeLanes(srv, workloadsWirerMap(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph, Log: log,
			}); err != nil {
				t.Fatalf("partial readiness must not refuse boot: %v", err)
			}
			if !strings.Contains(buf.String(), `"wave compute lane is on but unconfigured"`) {
				t.Errorf("logs missing unconfigured error: %s", buf.String())
			}
			h := srv.Handler(api.DefaultV0Sunset)
			for _, rt := range workloadsBootRoutes {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveBootReq(rt.method, rt.path, "", "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("%s (%s) = %d %q, want local 503 unconfigured", tc.name, rt.path, rec.Code, rec.Body.String())
				}
				if ra := rec.Header().Get("Retry-After"); ra != "" {
					t.Errorf("%s Retry-After = %q, want empty", rt.path, ra)
				}
			}
		})
	}
	t.Run("nil servicesReader and nil-store mux guards fail closed", func(t *testing.T) {
		t.Parallel()
		_, _, _, graph, _, _ := setupWorkloadsTestDeps(t, "http://core.invalid", bootEnv(workloadsAllOnEnv(nil)), nil)
		if _, missing, err := wireWorkloadsContextWaveLane(waveLaneBootDeps{
			Boot: &boot{}, Getenv: bootEnv(workloadsAllOnEnv(nil)), APIKey: "key", Graph: graph,
		}); err != nil || len(missing) == 0 {
			t.Fatalf("nil servicesReader = (%v, %v), want missing report", missing, err)
		}
		for _, db := range []*sql.DB{nil, newWorkloadsBootPGDB(t, 2)} {
			if _, err := buildWorkloadsMuxForFlag(bootEnv(nil), "key", db, nil, nil, nil, api.WorkloadsContextComputeEnvVar); err == nil {
				t.Fatalf("buildWorkloadsMuxForFlag(db=%v, nil graph) must refuse", db != nil)
			}
		}
	})
}

func TestWorkloadsBootLazyServicesReaderSharing(t *testing.T) {
	clearWorkloadsBinaryEnv(t)
	t.Setenv(api.ServicesComputeEnvVar, "1")
	t.Setenv(api.WorkloadsContextComputeEnvVar, "1")
	t.Setenv(api.WorkloadsStoryComputeEnvVar, "1")
	core := screamingCore(t)
	defer core.Close()

	env := bootEnv(workloadsAllOnEnv(map[string]string{api.ServicesComputeEnvVar: "1"}))
	log, buf := bootLog()
	srv := newServer(core.URL, "key", log)
	apiSrv, b, _, graph, opens, probes := setupWorkloadsTestDeps(t, core.URL, env, log)

	var muxBuilds atomic.Int32
	deps := waveLaneBootDeps{Boot: b, Server: apiSrv, Getenv: env, APIKey: "key", Graph: graph, Log: log}
	wlRT := workloadsRuntimeFor(deps)
	origBuildMux := wlRT.buildMux
	wlRT.buildMux = func(g func(string) string, k string, db *sql.DB, q coreserve.GraphQuery, ins *coreserve.Instruments, l *slog.Logger, flag string) (http.Handler, error) {
		muxBuilds.Add(1)
		return origBuildMux(g, k, db, q, ins, l, flag)
	}

	if err := applyWaveComputeLanes(apiSrv, workloadsWirerMap(), deps); err != nil {
		t.Fatalf("applyWaveComputeLanes = %v", err)
	}
	if _, err := srv.applyPostWaveLanes(b, apiSrv, graph, &supplyChainChainSource{}); err != nil {
		t.Fatalf("applyPostWaveLanes = %v", err)
	}
	if opens.Load() != 1 || probes.Load() != 1 || muxBuilds.Load() != 1 {
		t.Fatalf("opens=%d probes=%d muxBuilds=%d, want 1/1/1", opens.Load(), probes.Load(), muxBuilds.Load())
	}
	if countClosersNamed(b, servicesReadPoolCloser) != 1 || countClosersNamed(b, graphReadPoolCloser) != 1 || countClosersNamed(b, otelProvidersCloser) != 1 {
		t.Fatalf("unexpected closer counts: closers=%v", closerNames(b))
	}
	if !strings.Contains(buf.String(), `"db_ready":true`) {
		t.Errorf("logs missing services db_ready=true: %s", buf.String())
	}

	h := apiSrv.Handler(api.DefaultV0Sunset)
	for _, target := range []string{
		"/api/v0/workloads/workload:repo-pay:payments/context",
		"/api/v1/workloads/workload:payments/story",
		"/api/v0/services/payments/context",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(http.MethodGet, target, "", "Bearer key"))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
	}
}

func TestWorkloadsBootErrorsAndDirectV1Wrapper(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")

	for _, tc := range []struct {
		name, uri, dsn string
		wantErr        string
		extraConns     int
		failMux        bool
	}{
		{"invalid profile", "", "", g2PureQueryProfileEnv, 0, false},
		{"invalid graph URI", ":::bogus:::", "", "graph", 0, false},
		{"invalid services DSN", "", "postgres://u:secretpw@h:notaport/db", servicesread.DSNEnv, 0, false},
		{"budget overflow", "", "", "primary-line pool budget", poolbudget.PrimaryPerReplicaShare(), false},
		{"buildMux error", "", "", boom.Error(), 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vars := workloadsAllOnEnv(nil)
			if tc.name == "invalid profile" {
				vars[g2PureQueryProfileEnv] = "local_lightweight"
			}
			if tc.uri != "" {
				vars[graphread.EnvURI] = tc.uri
			}
			if tc.dsn != "" {
				vars[servicesread.DSNEnv] = tc.dsn
			}
			env := bootEnv(vars)
			srv, b, _, g, _, _ := setupWorkloadsTestDeps(t, "http://core.invalid", env, nil)
			if tc.extraConns > 0 {
				b.wavePrimaryPools = []primaryLineTerm{{name: "prior", conns: tc.extraConns}}
			}
			deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Graph: g}
			if tc.failMux {
				workloadsRuntimeFor(deps).buildMux = func(func(string) string, string, *sql.DB, coreserve.GraphQuery, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error) {
					return nil, boom
				}
			}
			_, _, err := wireWorkloadsContextWaveLane(deps)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || strings.Contains(err.Error(), "secretpw") {
				t.Fatalf("%s err = %v, want %q without secret leak", tc.name, err, tc.wantErr)
			}
		})
	}
	t.Run("graph open error", func(t *testing.T) {
		t.Parallel()
		gEnv := bootEnv(workloadsAllOnEnv(nil))
		badOpenGraph := newGraphReadRuntime(&boot{}, gEnv)
		badOpenGraph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
		if _, _, err := wireWorkloadsContextWaveLane(waveLaneBootDeps{Boot: &boot{}, Getenv: gEnv, APIKey: "key", Graph: badOpenGraph}); !errors.Is(err, boom) {
			t.Fatalf("graph open err = %v, want %v", err, boom)
		}
	})

	t.Run("direct handler invocation rewrites /api/v1/ including RawPath", func(t *testing.T) {
		t.Parallel()
		env := bootEnv(workloadsAllOnEnv(nil))
		srv, b, _, g, _, _ := setupWorkloadsTestDeps(t, "http://core.invalid", env, nil)
		h, missing, err := wireWorkloadsStoryWaveLane(waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: env, APIKey: "key", Graph: g,
		})
		if err != nil || len(missing) != 0 || h == nil {
			t.Fatalf("wireWorkloadsStoryWaveLane = (%v, %v, %v)", h, missing, err)
		}
		req := waveBootReq(http.MethodGet, "/api/v1/workloads/workload:payments/story", "", "Bearer key")
		req.URL.RawPath = "/api/v1/workloads/workload:payments/story"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"workload_id":"workload:repo-pay:payments"`) {
			t.Fatalf("direct v1 = %d %q, want 200 with resolved workload_id", rec.Code, rec.Body.String())
		}
	})
}

func TestWorkloadsBootBinaryBuildFullStack(t *testing.T) {
	for _, rt := range workloadsBootRoutes {
		for _, flagVal := range []string{"1", "true"} {
			t.Run(string(rt.lane)+"="+flagVal, func(t *testing.T) {
				core := screamingCore(t)
				defer core.Close()
				clearWorkloadsBinaryEnv(t)
				t.Setenv(api.WaveComputeEnvVar(rt.lane), flagVal)

				h, err := testHandler(t, newServer(core.URL, "key", nil))
				if err != nil {
					t.Fatalf("build() = %v", err)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveBootReq(rt.method, rt.path, "", "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("%s=%s = %d %q, want local 503", api.WaveComputeEnvVar(rt.lane), flagVal, rec.Code, rec.Body.String())
				}
				unauth := httptest.NewRecorder()
				h.ServeHTTP(unauth, waveBootReq(rt.method, rt.path, "", ""))
				if unauth.Code != http.StatusUnauthorized {
					t.Fatalf("keyless = %d, want 401", unauth.Code)
				}

				relayCore, relayHits := countingCore(t)
				relayH, err := testHandler(t, newServer(relayCore.URL, "key", nil))
				if err != nil {
					t.Fatalf("build(relay) = %v", err)
				}
				for _, r := range []*http.Request{
					waveBootReq(rt.method, rt.path, "", "Bearer foreign-scoped-token"),
					func() *http.Request {
						req := waveBootReq(rt.method, rt.path, "", "")
						req.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
						return req
					}(),
				} {
					rRec := httptest.NewRecorder()
					relayH.ServeHTTP(rRec, r)
					if rRec.Code != http.StatusOK || !strings.Contains(rRec.Body.String(), `"relayed":true`) {
						t.Fatalf("foreign relay = %d %q, want 200 relay", rRec.Code, rRec.Body.String())
					}
				}
				if relayHits.Load() != 2 {
					t.Fatalf("relayHits = %d, want 2", relayHits.Load())
				}
			})
		}
	}

	t.Run("nil Getenv defaults to process env on profile refusal", func(t *testing.T) {
		clearWorkloadsBinaryEnv(t)
		t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
		if _, _, err := wireWorkloadsContextWaveLane(waveLaneBootDeps{APIKey: "key"}); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
			t.Fatalf("wireWorkloadsContextWaveLane(nil Getenv) = %v, want %s refusal", err, g2PureQueryProfileEnv)
		}
	})
}
