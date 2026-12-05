// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const compareReaderDSN = "postgres://compare_role:pw@127.0.0.1:1/eshu?sslmode=disable"

var errCompareSeamBoom = errors.New("compare reader seam boom")

type countingCompareSource struct {
	calls   int
	reader  *compareReader
	missing []string
	err     error
}

func (c *countingCompareSource) source() (*compareReader, []string, error) {
	c.calls++
	return c.reader, c.missing, c.err
}

func compareEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.CompareComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

func compareReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{compareread.DSNEnv: compareReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return bootEnv(vars)
}

func newTestCompareReaderRuntime(t *testing.T, getenv func(string) string) (*compareReaderRuntime, *boot, *bytes.Buffer, *atomic.Int32) {
	t.Helper()
	b := &boot{}
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	srv := api.NewServer("http://core.invalid", "key")
	rt := newCompareReaderRuntime(b, srv, getenv, log)
	var opens atomic.Int32
	rt.open = func(cfg compareread.Config, _ compareread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return statusFakePool(t, cfg.MaxConns()), nil
	}
	rt.probe = func(context.Context, *sql.DB) (compareread.Report, error) {
		return compareread.Report{Verdict: compareread.VerdictCompatible}, nil
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, &logs, &opens
}

// TestCompareRequestBudgetUnderServerWriteTimeout pins the server
// write-timeout headroom invariant: CompareRequestBudget (30 s) must
// stay strictly under serverWriteTimeout (45 s) so the dest seam can
// always write its retryable 503 before the HTTP server cuts the wire.
func TestCompareRequestBudgetUnderServerWriteTimeout(t *testing.T) {
	t.Parallel()
	if api.CompareRequestBudget >= serverWriteTimeout {
		t.Fatalf("api.CompareRequestBudget = %v >= serverWriteTimeout %v", api.CompareRequestBudget, serverWriteTimeout)
	}
}

func TestApplyCompareComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()
	vars := compareEnv(nil)
	vars[api.CompareComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	graph := newGraphReadRuntime(&boot{}, env.get)
	src := &countingCompareSource{reader: &compareReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyCompareCompute(srv, env.get, "key", graph, src.source, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.CompareComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if graph.loadBuilt || graph.source != nil || src.calls != 0 {
		t.Errorf("OFF touched stores: loadBuilt=%v graph=%v srcCalls=%d", graph.loadBuilt, graph.source != nil, src.calls)
	}
}

func TestApplyCompareComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()
	get := bootEnv(compareEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	if err := applyCompareCompute(srv, get, "", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want boot with lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want ERROR naming enforcement source", logs.String())
	}
	if graph.source != nil {
		t.Error("graph opened without enforcement source")
	}
}

func TestApplyCompareComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()
	get := bootEnv(compareEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCompareCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.CompareComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want refusal under compare flag without password", err)
	}
}

func TestApplyCompareComputeGraphAbsentBootsNotReady503(t *testing.T) {
	t.Parallel()
	core := screamingCore(t)
	defer core.Close()
	get := bootEnv(map[string]string{api.CompareComputeEnvVar: "1"})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	// Provide a READY reader so graphReady=false, dbReady=true is genuinely isolated.
	ready := (&countingCompareSource{reader: &compareReader{DB: statusFakePool(t, 2)}}).source
	if err := applyCompareCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) ||
		!strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want missing graph, graph_ready=false, db_ready=true, library=false", logs.String())
	}
	rec := bootComparePost(srv.Handler(api.DefaultV0Sunset), `{"workload_id":"w","left":"staging","right":"prod"}`, context.Background())
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" ||
		!strings.Contains(rec.Body.String(), "compare compute is not configured") {
		t.Fatalf("graph-absent = %d Retry-After=%q %q, want permanent local 503", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
}

func TestApplyCompareComputeReaderMissingBootsNotReady503(t *testing.T) {
	t.Parallel()
	core := screamingCore(t)
	defer core.Close()
	b := &boot{}
	get := bootEnv(compareEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	missing := (&countingCompareSource{missing: []string{"reader pool (" + compareread.DSNEnv + ")"}}).source
	if err := applyCompareCompute(srv, get, "key", graph, missing, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) ||
		!strings.Contains(logs.String(), `"library":false`) || !strings.Contains(logs.String(), compareread.DSNEnv) {
		t.Errorf("logs = %s, want graph_ready=true db_ready=false library=false", logs.String())
	}
	rec := bootComparePost(srv.Handler(api.DefaultV0Sunset), `{"workload_id":"w","left":"staging","right":"prod"}`, context.Background())
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" ||
		!strings.Contains(rec.Body.String(), "compare compute is not configured") {
		t.Fatalf("reader-missing = %d Retry-After=%q %q, want permanent local 503", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
}

func TestApplyCompareComputeReaderErrorRefusesBoot(t *testing.T) {
	t.Parallel()
	get := bootEnv(compareEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	broken := (&countingCompareSource{err: errCompareSeamBoom}).source
	err := applyCompareCompute(srv, get, "key", graph, broken, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.CompareComputeEnvVar) {
		t.Fatalf("err = %v, want refusal under compare flag", err)
	}
}

// TestApplyCompareComputeEndToEndHandlerWiring drives the boot-built
// srv.Handler() over a real applyCompareCompute call backed by an
// in-process graphread.Source and scripted content_files *sql.DB.
// Dropping ANY of WithCompareCompute, WithCompareLibrary,
// WithCompareGraphReady, WithCompareDBReady, Graph: runner, DB: pool,
// or .WithCoreCallerDeadline() causes this test to fail red.
func TestApplyCompareComputeEndToEndHandlerWiring(t *testing.T) {
	t.Parallel()
	core := screamingCore(t)
	defer core.Close()

	b := &boot{}
	get := bootEnv(compareEnv(nil))
	graph := newGraphReadRuntime(b, get)
	graph.openSource = func(cfg graphread.Config) (*graphread.Source, error) {
		return graphread.NewSource(bootCompareGraphFactory{}, cfg)
	}
	pgPool := sql.OpenDB(bootComparePGConnector{})
	t.Cleanup(func() { _ = pgPool.Close() })

	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	ready := (&countingCompareSource{reader: &compareReader{DB: pgPool}}).source
	if err := applyCompareCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("applyCompareCompute: %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) ||
		!strings.Contains(logs.String(), `"library":true`) {
		t.Fatalf("logs = %s, want graph_ready=true db_ready=true library=true", logs.String())
	}

	handler := srv.Handler(api.DefaultV0Sunset)
	const reqBody = `{"workload_id":"workload:repo-1:orders","left":"staging","right":"prod"}`

	// 1) Inferred environment proves compute flag, library, graphReady,
	//    dbReady, Graph: runner, AND DB: pool are all wired end-to-end.
	//    (Without DB: pool, staging silently degrades to unsupported/0.)
	rec := bootComparePost(handler, reqBody, context.Background())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"inferred"`) ||
		!strings.Contains(rec.Body.String(), `"confidence":0.35`) {
		t.Fatalf("boot handler inferred = %d %q, want 200 status=inferred confidence=0.35", rec.Code, rec.Body.String())
	}

	// 2) Expired plain caller deadline proves .WithCoreCallerDeadline()
	//    is wired: returns 500 fixed message (dropping
	//    WithCoreCallerDeadline turns this into 504).
	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	recExp := bootComparePost(handler, reqBody, expiredCtx)
	if recExp.Code != http.StatusInternalServerError || !strings.Contains(recExp.Body.String(), "environment comparison workload lookup failed") {
		t.Fatalf("boot handler expired caller deadline = %d %q, want 500 fixed message (WithCoreCallerDeadline)", recExp.Code, recExp.Body.String())
	}
}

func TestApplyCompareComputeShieldsMuxFromPoisonedEnv(t *testing.T) {
	t.Parallel()
	b := &boot{}
	// Poison ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER: if buildCompareMuxForFlag
	// forwarded getenv instead of compareGateGetenv(), coreserve.NewCoreServeMux
	// would reject this invalid embedder value.
	get := bootEnv(compareEnv(map[string]string{
		"ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER": "bogus-invalid",
	}))
	graph := newGraphReadRuntime(b, get)
	graph.openSource = func(cfg graphread.Config) (*graphread.Source, error) {
		return graphread.NewSource(bootCompareGraphFactory{}, cfg)
	}
	pgPool := sql.OpenDB(bootComparePGConnector{})
	t.Cleanup(func() { _ = pgPool.Close() })
	srv := api.NewServer("http://core.invalid", "key")
	ready := (&countingCompareSource{reader: &compareReader{DB: pgPool}}).source
	if err := applyCompareCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("applyCompareCompute failed under poisoned embedder env (compareGateGetenv bypassed?): %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
}

func TestCompareGateGetenvReturnsEmpty(t *testing.T) {
	t.Parallel()
	get := compareGateGetenv()
	for _, key := range []string{"", "ESHU_API_KEY", "ESHU_QUERY_PROFILE", api.CompareComputeEnvVar, compareread.DSNEnv} {
		if got := get(key); got != "" {
			t.Errorf("compareGateGetenv()(%q) = %q, want empty", key, got)
		}
	}
}

func TestBuildCompareMuxRefusesNilDependencies(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := buildCompareMuxForFlag(nil, bootEnv(nil), "key", nil, nil, nil, log, "flag"); err == nil ||
		!strings.Contains(err.Error(), "needs both the graph source and the reader pool") {
		t.Fatalf("err = %v, want refusal naming both dependencies", err)
	}
	if _, err := buildCompareMuxForFlag(nil, bootEnv(nil), "key", statusFakePool(t, 2), nil, nil, log, "flag"); err == nil {
		t.Fatal("nil graph must refuse mux build")
	}
}

// TestCompareReaderTwentyTwoTermBoundary pins the full twenty-two-term
// primary-line sum at the 124 share and refuses at 126.
func TestCompareReaderTwentyTwoTermBoundary(t *testing.T) {
	t.Parallel()
	attach21 := func(t *testing.T, b *boot, writer int) {
		t.Helper()
		contentPredecessors{
			auth: 4, writer: writer, delta: 3, collector: 2, supply: 2,
			suppression: 2, codeFlow: 2, codeContent: 2, status: 2,
			impact: 2, repositories: 2, findings: 2, packageRegistry: 2,
		}.attach(t, b)
		b.contentReader = &contentReaderRuntime{db: statusFakePool(t, 2)}
		b.searchReader = &searchReaderRuntime{db: statusFakePool(t, 2)}
		b.workItemReader = &workItemReaderRuntime{db: statusFakePool(t, 2)}
		b.serviceCatalogReader = &serviceCatalogReaderRuntime{db: statusFakePool(t, 2)}
		b.wavePrimaryPools = []primaryLineTerm{
			{name: "manifest reader", conns: 2},
			{name: "correlations reader", conns: 2},
			{name: "incident reader", conns: 2},
		}
		b.codeownersReader = &codeownersReaderRuntime{db: statusFakePool(t, 2)}
	}
	t.Run("124 passes", func(t *testing.T) {
		t.Parallel()
		rt, b, logs, _ := newTestCompareReaderRuntime(t, compareReaderEnv(nil))
		attach21(t, b, 79) // 4 + 79 + 3 + 2*19 = 124
		reader, missing, err := rt.source()
		if err != nil || reader == nil || len(missing) != 0 {
			t.Fatalf("source = (%v, %v, %v), want 22-term sum of 124 to pass", reader, missing, err)
		}
		want := fmt.Sprintf(`"primary_line_total":%d}`, poolbudget.PrimaryLine(124).Total())
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	})
	t.Run("126 refuses before open", func(t *testing.T) {
		t.Parallel()
		rt, b, _, opens := newTestCompareReaderRuntime(t, compareReaderEnv(nil))
		attach21(t, b, 81) // 4 + 81 + 3 + 2*19 = 126 > 124
		_, _, err := rt.source()
		want := "+ search reader 2 + work-item evidence reader 2 + service-catalog reader 2 + manifest reader 2 + correlations reader 2 + incident reader 2 + codeowners reader 2 + compare reader 2"
		if err == nil || !strings.Contains(err.Error(), want) || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want refusal naming %q before open", err, opens.Load(), want)
		}
	})
}

func TestCompareReaderUnconfiguredDSNReturnsMissing(t *testing.T) {
	t.Parallel()
	rt, _, _, opens := newTestCompareReaderRuntime(t, bootEnv(nil))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || opens.Load() != 0 || len(missing) != 1 || !strings.Contains(missing[0], compareread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v) opens=%d, want missing %s and 0 opens", reader, missing, err, opens.Load(), compareread.DSNEnv)
	}
}

func TestCompareReaderLaneTelemetryReusesEarlierLanes(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(*boot, *telemetry){
		"waveTelemetry":    func(b *boot, tel *telemetry) { b.waveTelemetry = tel },
		"codeownersReader": func(b *boot, tel *telemetry) { b.codeownersReader = &codeownersReaderRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _ := newTestCompareReaderRuntime(t, compareReaderEnv(nil))
			shared := &telemetry{}
			setup(b, shared)
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
				t.Fatal("buildTelemetry must not be called when earlier lane telemetry exists")
				return nil, nil
			}
			got, owned, err := rt.laneTelemetry()
			if err != nil || owned || got != shared {
				t.Fatalf("laneTelemetry = (%p, %v, %v), want (%p, false, nil)", got, owned, err, shared)
			}
		})
	}
}

func TestCompareReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		report compareread.Report
		err    error
		want   string
	}{
		"incompatible": {compareread.Report{Verdict: compareread.VerdictIncompatible, Missing: []string{"content_files.content"}}, nil, "incompatible"},
		"absent":       {compareread.Report{Verdict: compareread.VerdictAbsent, Missing: []string{"table content_files"}}, nil, "absent"},
		"query failed": {compareread.Report{}, errors.New("probe timeout"), "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, _, _, _ := newTestCompareReaderRuntime(t, compareReaderEnv(nil))
			rt.probe = func(context.Context, *sql.DB) (compareread.Report, error) {
				return tc.report, tc.err
			}
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) == 0 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want nil reader + missing containing %q", reader, missing, err, tc.want)
			}
		})
	}
}

func bootComparePost(handler http.Handler, body string, ctx context.Context) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/compare/environments", strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

type bootCompareGraphFactory struct{}

func (bootCompareGraphFactory) NewReadSession(context.Context) graphread.Session {
	return bootCompareGraphSession{}
}
func (bootCompareGraphFactory) Close(context.Context) error { return nil }

type bootCompareGraphSession struct{}

func (bootCompareGraphSession) Close(context.Context) error { return nil }

func (bootCompareGraphSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch {
	case strings.Contains(cypher, "MATCH (w:Workload) WHERE w.id = $workload_id"):
		return []map[string]any{{"id": "workload:repo-1:orders", "name": "orders", "kind": "service", "repo_id": "repo-1"}}, nil
	case strings.Contains(cypher, "MATCH (i:WorkloadInstance)") && params["environment"] == "prod":
		return []map[string]any{{"id": "wi:orders:prod", "name": "orders-prod", "kind": "deployment", "environment": "prod", "workload_id": "workload:repo-1:orders"}}, nil
	default:
		return nil, nil
	}
}

func (s bootCompareGraphSession) RunSingle(ctx context.Context, cypher string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	rows, err := s.Run(ctx, cypher, params, timeout)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

type bootComparePGConnector struct{}

func (bootComparePGConnector) Connect(context.Context) (driver.Conn, error) {
	return bootComparePGConn{}, nil
}
func (bootComparePGConnector) Driver() driver.Driver { return bootComparePGDriver{} }

type bootComparePGDriver struct{}

func (bootComparePGDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type bootComparePGConn struct{}

func (bootComparePGConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (bootComparePGConn) Close() error                             { return nil }
func (bootComparePGConn) Begin() (driver.Tx, error)                { return nil, errors.New("no tx") }
func (bootComparePGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (bootComparePGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	content := ""
	if strings.Contains(query, "AND relative_path = $2") {
		content = "environment: staging\nhost: orders.staging.example.com\n"
	}
	return &bootComparePGRows{row: []driver.Value{
		"repo-1", "deploy/orders/staging.yaml", "sha-1", content, "hash-1", int64(2), "yaml", "config",
	}}, nil
}

type bootComparePGRows struct {
	row  []driver.Value
	done bool
}

func (*bootComparePGRows) Columns() []string {
	return []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"}
}
func (*bootComparePGRows) Close() error { return nil }
func (r *bootComparePGRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(dest, r.row)
	return nil
}
