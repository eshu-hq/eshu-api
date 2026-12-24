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

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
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
	vars[pgpools.ReadDSNEnv] = servicesReaderDSN
	return vars
}

func clearWorkloadsBinaryEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"ESHU_API_READ_DSN", "ESHU_API_READ_DSN",
		g2PureQueryProfileEnv, pgpools.ReadDSNEnv, pgpools.ReadMaxConnsEnv,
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

// setupWorkloadsTestDeps stages the one cohesive read pool (#889)
// when the env carries a parseable read DSN and returns the shared
// DB handle the services reader must bind.
func setupWorkloadsTestDeps(t *testing.T, coreURL string, env func(string) string, log *slog.Logger) (*api.Server, *boot, *servicesReaderRuntime, *graphReadRuntime, *sql.DB) {
	t.Helper()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	shared := newWorkloadsBootPGDB(t, 2)
	if env != nil && strings.HasPrefix(env(pgpools.ReadDSNEnv), "postgres://") {
		b.pgPools = stagedPGRead(shared)
	}
	svcRT := newServicesReaderRuntime(b, srv, env, log)
	b.servicesReader = svcRT
	graph := newGraphReadRuntime(b, env)
	graph.openSource = testGraphOpen
	return srv, b, svcRT, graph, shared
}

func TestWorkloadsInitRegistersWaveLanes(t *testing.T) {
	t.Parallel()
	for _, rt := range workloadsBootRoutes {
		if waveLaneWirers[rt.lane] == nil {
			t.Fatalf("waveLaneWirers[%s] is nil, want registered via init()", rt.lane)
		}
	}
}

func TestWorkloadsBootUnconfiguredOpensNothing(t *testing.T) {
	t.Parallel()
	env := &recordingEnv{vars: map[string]string{
		pgpools.ReadMaxConnsEnv: "4",
		graphread.EnvMaxConns:   "4",
	}}

	srv, b, _, graph, _ := setupWorkloadsTestDeps(t, "", env.get, slog.New(slog.DiscardHandler))
	if err := applyWaveComputeLanes(srv, workloadsWirerMap(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key", Graph: graph,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes unconfigured = %v", err)
	}
	if b.servicesReader.built || graph.loadBuilt || len(b.pools) != 0 {
		t.Fatalf("unconfigured touched stores: svcBuilt=%v graphBuilt=%v pools=%d", b.servicesReader.built, graph.loadBuilt, len(b.pools))
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, rt := range workloadsBootRoutes {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(rt.method, rt.path, "", "Bearer key"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unconfigured %s = %d %q, want local unconfigured 503", rt.path, rec.Code, rec.Body.String())
		}
	}
}

func TestWorkloadsBootStrictDualStoreFailClosed503(t *testing.T) {
	t.Parallel()

	t.Run("missing apiKey fails closed without opening stores", func(t *testing.T) {
		t.Parallel()
		env := bootEnv(workloadsAllOnEnv(nil))
		_, b, _, graph, _ := setupWorkloadsTestDeps(t, "", env, nil)
		srv := api.NewServer("")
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

			vars := map[string]string{}
			if tc.graphReady {
				for k, v := range graphEnv(nil) {
					vars[k] = v
				}
			}
			if tc.dbReady {
				vars[pgpools.ReadDSNEnv] = servicesReaderDSN
			}
			log, buf := bootLog()
			srv, b, _, graph, _ := setupWorkloadsTestDeps(t, "", bootEnv(vars), log)
			if err := applyWaveComputeLanes(srv, workloadsWirerMap(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph, Log: log,
			}); err != nil {
				t.Fatalf("partial readiness must not refuse boot: %v", err)
			}
			if !strings.Contains(buf.String(), `"wave compute lane is unconfigured"`) {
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
		_, _, _, graph, _ := setupWorkloadsTestDeps(t, "http://core.invalid", bootEnv(workloadsAllOnEnv(nil)), nil)
		if _, missing, err := wireWorkloadsContextWaveLane(waveLaneBootDeps{
			Boot: &boot{}, Getenv: bootEnv(workloadsAllOnEnv(nil)), APIKey: "key", Graph: graph,
		}); err != nil || len(missing) == 0 {
			t.Fatalf("nil servicesReader = (%v, %v), want missing report", missing, err)
		}
		for _, db := range []*sql.DB{nil, newWorkloadsBootPGDB(t, 2)} {
			if _, err := buildWorkloadsMuxForLane(bootEnv(nil), "key", db, nil, nil, nil, string(api.WaveLaneWorkloadsContext)); err == nil {
				t.Fatalf("buildWorkloadsMuxForLane(db=%v, nil graph) must refuse", db != nil)
			}
		}
	})
}

func TestWorkloadsBootLazyServicesReaderSharing(t *testing.T) {
	clearWorkloadsBinaryEnv(t)
	allOn := workloadsAllOnEnv(nil)
	for k, v := range allOn {
		t.Setenv(k, v)
	}

	env := bootEnv(allOn)
	log, buf := bootLog()
	srv := newServer("key", log)
	apiSrv, b, svcRT, graph, sharedDB := setupWorkloadsTestDeps(t, "", env, log)

	var muxBuilds atomic.Int32
	deps := waveLaneBootDeps{Boot: b, Server: apiSrv, Getenv: env, APIKey: "key", Graph: graph, Log: log}
	wlRT := workloadsRuntimeFor(deps)
	origBuildMux := wlRT.buildMux
	wlRT.buildMux = func(g func(string) string, k string, db *sql.DB, q localquery.GraphQuery, ins *localtelemetry.Instruments, l *slog.Logger, flag string) (http.Handler, error) {
		muxBuilds.Add(1)
		return origBuildMux(g, k, db, q, ins, l, flag)
	}

	if err := applyWaveComputeLanes(apiSrv, workloadsWirerMap(), deps); err != nil {
		t.Fatalf("applyWaveComputeLanes = %v", err)
	}
	if _, err := srv.applyPostWaveLanes(b, apiSrv, graph, &supplyChainChainSource{}); err != nil {
		t.Fatalf("applyPostWaveLanes = %v", err)
	}
	if muxBuilds.Load() != 1 {
		t.Fatalf("muxBuilds=%d, want 1 (shared services reader built once)", muxBuilds.Load())
	}
	if !svcRT.built || svcRT.db != sharedDB {
		t.Fatalf("services reader built=%v db=%p, want built over the shared read pool %p", svcRT.built, svcRT.db, sharedDB)
	}
	if countClosersNamed(b, graphReadPoolCloser) != 1 || countClosersNamed(b, otelProvidersCloser) != 1 {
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
		name, uri string
		wantErr   string
		failMux   bool
	}{
		{"invalid profile", "", g2PureQueryProfileEnv, false},
		{"invalid graph URI", ":::bogus:::", "graph", false},
		{"buildMux error", "", boom.Error(), true},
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
			env := bootEnv(vars)
			srv, b, _, g, _ := setupWorkloadsTestDeps(t, "http://core.invalid", env, nil)
			deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Graph: g}
			if tc.failMux {
				workloadsRuntimeFor(deps).buildMux = func(func(string) string, string, *sql.DB, localquery.GraphQuery, *localtelemetry.Instruments, *slog.Logger, string) (http.Handler, error) {
					return nil, boom
				}
			}
			_, _, err := wireWorkloadsContextWaveLane(deps)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || strings.Contains(err.Error(), "secretpw") {
				t.Fatalf("%s err = %v, want %q without secret leak", tc.name, err, tc.wantErr)
			}
		})
	}
	// Cohesive boot (#889): an unparseable read DSN refuses in
	// pgpools.LoadConfig at pool open, and primary-line overflow
	// is caught by applyWaveComputeLanes' validateCurrentPrimaryLine
	// after the wirer builds over the shared pool.
	t.Run("invalid services DSN refuses at pg pool open", func(t *testing.T) {
		t.Parallel()
		badSrv := api.NewServer("key")
		_, err := openPGPools(&boot{api: badSrv}, badSrv, bootEnv(map[string]string{
			pgpools.ReadDSNEnv: "postgres://u:secretpw@[::1/db",
		}), nil)
		if err == nil || !strings.Contains(err.Error(), pgpools.ReadDSNEnv) || strings.Contains(err.Error(), "secretpw") {
			t.Fatalf("err = %v, want refusal naming %s without secret leak", err, pgpools.ReadDSNEnv)
		}
	})

	t.Run("budget overflow", func(t *testing.T) {
		t.Parallel()
		env := bootEnv(workloadsAllOnEnv(nil))
		srv, b, _, g, _ := setupWorkloadsTestDeps(t, "http://core.invalid", env, nil)
		b.wavePrimaryPools = []primaryLineTerm{{name: "prior", conns: poolbudget.PrimaryPerReplicaShare()}}
		err := applyWaveComputeLanes(srv, workloadsWirerMap(), waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: env, APIKey: "key", Graph: g,
		})
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("err = %v, want primary-line pool budget refusal", err)
		}
	})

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
		srv, b, _, g, _ := setupWorkloadsTestDeps(t, "http://core.invalid", env, nil)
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
		t.Run(string(rt.lane), func(t *testing.T) {
			clearWorkloadsBinaryEnv(t)

			h, err := testHandler(t, newServer("key", nil))
			if err != nil {
				t.Fatalf("build() = %v", err)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveBootReq(rt.method, rt.path, "", "Bearer key"))
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("%s = %d %q, want local 503", rt.lane, rec.Code, rec.Body.String())
			}
			unauth := httptest.NewRecorder()
			h.ServeHTTP(unauth, waveBootReq(rt.method, rt.path, "", ""))
			if unauth.Code != http.StatusUnauthorized {
				t.Fatalf("keyless = %d, want 401", unauth.Code)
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
				h.ServeHTTP(rRec, r)
				if rRec.Code != http.StatusUnauthorized {
					t.Fatalf("foreign cred = %d %q, want 401", rRec.Code, rRec.Body.String())
				}
			}
		})
	}

	t.Run("nil Getenv defaults to process env on profile refusal", func(t *testing.T) {
		clearWorkloadsBinaryEnv(t)
		t.Setenv(graphread.EnvURI, "bolt://127.0.0.1:7687")
		t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
		if _, _, err := wireWorkloadsContextWaveLane(waveLaneBootDeps{APIKey: "key"}); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
			t.Fatalf("wireWorkloadsContextWaveLane(nil Getenv) = %v, want %s refusal", err, g2PureQueryProfileEnv)
		}
	})
}
