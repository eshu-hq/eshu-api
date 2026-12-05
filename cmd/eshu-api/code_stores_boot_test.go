// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codecontentread"
)

// errCodeStoresSeamBoom is the fixed seam failure the boot-refusal legs feed.
var errCodeStoresSeamBoom = errors.New("code stores seam refused")

// codeStoresEnv is a code-stores environment with overrides: the
// content DSN plus a loopback Neo4j env the lazy driver open
// accepts without dialing.
func codeStoresEnv(extra map[string]string) func(string) string {
	vars := map[string]string{
		codecontentread.DSNEnv: readerDSN,
		"ESHU_GRAPH_BACKEND":   "neo4j",
		"ESHU_NEO4J_URI":       "bolt://127.0.0.1:1",
		"ESHU_NEO4J_USERNAME":  "neo4j",
		"ESHU_NEO4J_PASSWORD":  "test",
	}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestCodeStoresRuntime builds a code-stores runtime over a
// fresh boot with a compatible probe; contentOpens and graphOpens
// count pool and handle opens, verifies counts verify calls. The
// verify seam passes by default; the verify-failure test restores
// the production seam.
func newTestCodeStoresRuntime(t *testing.T, getenv func(string) string) (*codeStoresRuntime, *boot, *bytes.Buffer, *readerProbeCalls, *atomic.Int32, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newCodeStoresRuntime(b, srv, getenv, log)
	calls := &readerProbeCalls{}
	rt.probe = calls.wrap(fixedProbe(compatibleReport, nil))
	contentOpens := &atomic.Int32{}
	openContent := rt.openContent
	rt.openContent = func(cfg codecontentread.Config, opts codecontentread.OpenOptions) (*sql.DB, error) {
		contentOpens.Add(1)
		return openContent(cfg, opts)
	}
	graphOpens := &atomic.Int32{}
	openGraph := rt.openGraph
	rt.openGraph = func(ctx context.Context, getenv func(string) string, log *slog.Logger) (*coreserve.CodeGraph, error) {
		graphOpens.Add(1)
		return openGraph(ctx, getenv, log)
	}
	verifies := &atomic.Int32{}
	rt.verifyGraph = func(context.Context, *coreserve.CodeGraph) error {
		verifies.Add(1)
		return nil
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, contentOpens, graphOpens, verifies
}

// TestCodeStoresSourceWiresTheHandler pins the wired runtime: one
// memoized build, the CodeContentReadGrants probe, the pool and
// graph closers, and the boot log lines.
func TestCodeStoresSourceWiresTheHandler(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, contentOpens, graphOpens, verifies := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
	handler, stores, missing, err := rt.source()
	if err != nil || len(missing) != 0 || handler == nil || stores == nil {
		t.Fatalf("source = (%v, %v, %v, %v), want a handler over full stores", handler, stores, missing, err)
	}
	if stores.graph == nil || stores.contentDB == nil {
		t.Fatal("wired stores must hold the graph handle and the content pool")
	}
	again, _, _, _ := rt.source()
	if contentOpens.Load() != 1 || graphOpens.Load() != 1 || verifies.Load() != 1 {
		t.Fatalf("opens content %d graph %d verifies %d, want one memoized build", contentOpens.Load(), graphOpens.Load(), verifies.Load())
	}
	if again != handler {
		t.Fatal("second source must return the memoized handler")
	}
	if !reflect.DeepEqual(calls.grants, coreserve.CodeContentReadGrants()) {
		t.Fatalf("probe grants = %+v, want CodeContentReadGrants", calls.grants)
	}
	if got := strings.Join(closerNames(b), ","); got != codeContentReadPoolCloser+","+codeStoresGraphCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the graph then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"code stores graph configured","backend":"neo4j"`,
		`"msg":"code-content reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"role":"code-content reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if got := ackMetric(rec.Body.String(), "eshu_api_db_pool_max_open_connections", `pool="code_content_read"`); got != 2 {
		t.Fatalf("GET /metrics code_content_read max_open = %d, want 2", got)
	}
}

// TestCodeStoresSourceWithoutDSNIsMissing pins the missing piece:
// no content pool opens, but the graph still opens and the empty
// mux attaches.
func TestCodeStoresSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, contentOpens, graphOpens, _ := newTestCodeStoresRuntime(t, codeStoresEnv(map[string]string{codecontentread.DSNEnv: ""}))
	handler, stores, missing, err := rt.source()
	if err != nil || handler == nil || stores == nil || len(missing) != 1 || !strings.Contains(missing[0], codecontentread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v, %v), want the missing DSN with an empty mux", handler, stores, missing, err)
	}
	if contentOpens.Load() != 0 || calls.calls.Load() != 0 {
		t.Fatalf("content opens %d probes %d, want 0 and 0", contentOpens.Load(), calls.calls.Load())
	}
	if graphOpens.Load() != 1 || stores.graph == nil || stores.contentDB != nil {
		t.Fatal("the graph must still open while the content pool stays nil")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/bundles", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("empty mux = %d, want 404 until the lane leaves mount", rec.Code)
	}
}

// TestCodeStoresBudgetOverflowRefusesBoot pins the joint check so
// a regression dropping the content term from the sum flips the
// verdict: adminwrite 121 + an opened supply-chain pool of 2 + the
// content pool's 2 = 125 overflows the 124 share and the boot
// refuses — but without the supply-chain term the same demand is
// 123 and wires the lane.
func TestCodeStoresBudgetOverflowRefusesBoot(t *testing.T) {
	t.Parallel()

	rt, b, _, _, contentOpens, graphOpens, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 121}
	supplyDB := sql.OpenDB(&emptyRowsDB{})
	supplyDB.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = supplyDB.Close() })
	b.supplyChainReader = &supplyChainReaderRuntime{db: supplyDB}
	_, _, _, err := rt.source()
	want := "auth 0 + adminwrite 121 + delta-union reader 0 + collector-failure reader 0 + supply-chain reader 2 + supply-chain suppression writer 0 + code-flow reader 0 + code-content reader 2"
	if err == nil || !strings.Contains(err.Error(), want) || contentOpens.Load() != 0 || graphOpens.Load() != 0 {
		t.Fatalf("source err = %v (content opens %d graph opens %d), want the joint budget refusal naming %q before any open",
			err, contentOpens.Load(), graphOpens.Load(), want)
	}

	// Control: the identical demand minus the supply-chain term
	// (121 + 2 = 123 of 124) wires the lane, proving the supply term
	// is what tips the refusal above.
	rt2, _, _, _, contentOpens2, graphOpens2, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
	b2 := rt2.b
	b2.adminMutation = &adminMutationRuntime{perReplicaConns: 121}
	handler, stores, missing, err := rt2.source()
	if err != nil || len(missing) != 0 || handler == nil || stores == nil || contentOpens2.Load() != 1 || graphOpens2.Load() != 1 {
		t.Fatalf("control source = (%v, %v, %v, %v) opens %d/%d, want 121 + 2 = 123 to wire the lane",
			handler, stores, missing, err, contentOpens2.Load(), graphOpens2.Load())
	}
}

// TestCodeStoresVerifyFailureDegrades pins the real-verify failure
// leg: against the loopback Neo4j env the production verify fails,
// so stores.graph goes nil while the graph handle stays registered
// for the drain (single close, as on the graph-read lane), the
// content pool stays open, and the boot continues with the missing
// piece.
func TestCodeStoresVerifyFailureDegrades(t *testing.T) {
	t.Parallel()

	rt, b, logs, _, _, graphOpens, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
	rt.verifyGraph = newCodeStoresRuntime(rt.b, rt.srv, rt.getenv, rt.log).verifyGraph
	handler, stores, missing, err := rt.source()
	if err != nil || handler == nil || stores == nil {
		t.Fatalf("source = (%v, %v, %v, %v), want a degraded mux, never a refusal", handler, stores, missing, err)
	}
	if len(missing) != 1 || !strings.Contains(missing[0], "code stores graph (verify)") {
		t.Fatalf("missing = %v, want the graph verify piece", missing)
	}
	if stores.graph != nil || stores.contentDB == nil {
		t.Fatal("verify failure must nil the graph handle and keep the content pool open")
	}
	if graphOpens.Load() != 1 {
		t.Fatalf("graph opens = %d, want 1 (open, then verify, with the drain closer retained)", graphOpens.Load())
	}
	if got := strings.Join(closerNames(b), ","); !strings.Contains(got, codeContentReadPoolCloser) || !strings.Contains(got, codeStoresGraphCloser) {
		t.Fatalf("closers = %s, want both handles recorded for the drain", got)
	}
	if !strings.Contains(logs.String(), "code stores graph verify failed") {
		t.Fatalf("logs lack the verify-failure line:\n%s", logs.String())
	}
}

// TestNewCodeStoresRuntimeDefaultsNilLog pins the logger default:
// a nil log still wires the production seams.
func TestNewCodeStoresRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newCodeStoresRuntime(b, srv, codeStoresEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	for name, seam := range map[string]bool{
		"probe": rt.probe == nil, "openContent": rt.openContent == nil,
		"openGraph": rt.openGraph == nil, "verifyGraph": rt.verifyGraph == nil,
		"newHandler": rt.newHandler == nil, "buildTelemetry": rt.buildTelemetry == nil,
	} {
		if seam {
			t.Errorf("the runtime must wire the production %s seam", name)
		}
	}
}

// TestCodeStoresReusesBootTelemetry pins the reuse order: the
// mutation runtime's, else the supply-chain reader's, else the
// code-flow reader's; reuse records no telemetry closer of its own.
func TestCodeStoresReusesBootTelemetry(t *testing.T) {
	t.Parallel()

	for name, attach := range map[string]func(*boot, *telemetry){
		"mutation runtime": func(b *boot, tel *telemetry) { b.adminMutation = &adminMutationRuntime{tel: tel} },
		"supply reader":    func(b *boot, tel *telemetry) { b.supplyChainReader = &supplyChainReaderRuntime{tel: tel} },
		"code-flow reader": func(b *boot, tel *telemetry) { b.codeFlowReader = &codeFlowReaderRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
			tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { tel.shutdown(context.Background()) })
			attach(b, tel)
			built := false
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
				built = true
				return nil, errors.New("must not build owned telemetry on reuse")
			}
			handler, stores, missing, err := rt.source()
			if err != nil || handler == nil || stores == nil || len(missing) != 0 || built {
				t.Fatalf("source = (%v, %v, %v, %v), built %v: want reuse of the attached telemetry",
					handler, stores, missing, err, built)
			}
			for _, c := range b.pools {
				if c.name == otelProvidersCloser {
					t.Fatal("reused telemetry must not record its own closer")
				}
			}
			var out bytes.Buffer
			tel.writeMetrics(&out)
			if !strings.Contains(out.String(), `pool="code_content_read"`) {
				t.Fatal("the content pool gauges must register on the reused providers")
			}
		})
	}
}

// TestCodeStoresBootRefusals pins that seam failures refuse the
// boot: an invalid content configuration, invalid graph env, a
// telemetry build error, a pool open error, and handler build
// legs — all before or without any open they precede.
func TestCodeStoresBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("invalid content config", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, contentOpens, graphOpens, _ := newTestCodeStoresRuntime(t, codeStoresEnv(map[string]string{
			codecontentread.DSNEnv: "", codecontentread.MaxConnsEnv: "4",
		}))
		_, _, _, err := rt.source()
		if err == nil || !strings.Contains(err.Error(), codecontentread.MaxConnsEnv) || contentOpens.Load() != 0 || graphOpens.Load() != 0 {
			t.Fatalf("err = %v (opens %d/%d), want the configuration refusal before any open",
				err, contentOpens.Load(), graphOpens.Load())
		}
	})

	t.Run("invalid graph env", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, contentOpens, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(map[string]string{
			"ESHU_GRAPH_BACKEND": "bogus",
		}))
		_, _, _, err := rt.source()
		if err == nil || contentOpens.Load() != 0 {
			t.Fatalf("err = %v (content opens %d), want the graph refusal before any pool open", err, contentOpens.Load())
		}
	})

	t.Run("telemetry", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, contentOpens, graphOpens, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errCodeStoresSeamBoom }
		_, _, _, err := rt.source()
		if !errors.Is(err, errCodeStoresSeamBoom) || !strings.Contains(err.Error(), "otel providers") || contentOpens.Load() != 0 || graphOpens.Load() != 0 {
			t.Fatalf("err = %v (opens %d/%d), want the wrapped telemetry error before any open",
				err, contentOpens.Load(), graphOpens.Load())
		}
	})

	t.Run("pool open", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
		rt.openContent = func(codecontentread.Config, codecontentread.OpenOptions) (*sql.DB, error) {
			return nil, errCodeStoresSeamBoom
		}
		if _, _, _, err := rt.source(); !errors.Is(err, errCodeStoresSeamBoom) {
			t.Fatalf("err = %v, want the open error", err)
		}
	})

	t.Run("handler build error", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, contentOpens, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
		rt.newHandler = func(*codeStores) (http.Handler, error) { return nil, errCodeStoresSeamBoom }
		if _, _, _, err := rt.source(); !errors.Is(err, errCodeStoresSeamBoom) || contentOpens.Load() != 1 {
			t.Fatalf("err = %v (opens %d), want the handler error after the pool opened", err, contentOpens.Load())
		}
	})

	t.Run("no handler", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
		rt.newHandler = func(*codeStores) (http.Handler, error) { return nil, nil }
		handler, _, missing, err := rt.source()
		if err != nil || handler != nil || len(missing) != 1 || !strings.Contains(missing[0], "mount returned none") {
			t.Fatalf("source = (%v, %v, %v), want the missing handler piece", handler, missing, err)
		}
	})
}

// TestCodeStoresProbeFailureIsMissing pins the failed-probe leg:
// an incompatible verdict leaves one missing piece naming the
// content role over the empty mux (the pool and the verified graph
// both stay open), and a handler build failure on that branch
// refuses the boot.
func TestCodeStoresProbeFailureIsMissing(t *testing.T) {
	t.Parallel()

	incompatible := coreserve.AdminMutationSchemaReport{
		LedgerRead: true,
		Findings: []coreserve.AdminMutationSchemaFinding{
			{Kind: coreserve.AdminMutationFindingPrivilegeMissing, Schema: "public", Relation: "content_entities", Column: "source_cache"},
		},
	}
	rt, b, _, _, _, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
	rt.probe = fixedProbe(incompatible, nil)
	handler, stores, missing, err := rt.source()
	if err != nil || handler == nil || stores == nil || len(missing) != 1 || !strings.Contains(missing[0], codeContentProbeRole) {
		t.Fatalf("source = (%v, %v, %v, %v), want one missing probe piece naming the role", handler, stores, missing, err)
	}
	if stores.contentDB == nil || stores.graph == nil {
		t.Fatal("the pool and the verified graph must stay open on a failed probe")
	}
	if got := strings.Join(closerNames(b), ","); !strings.Contains(got, codeContentReadPoolCloser) {
		t.Fatalf("closers = %s, want the opened pool recorded for the drain", got)
	}

	t.Run("handler error", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
		rt.probe = fixedProbe(incompatible, nil)
		rt.newHandler = func(*codeStores) (http.Handler, error) { return nil, errCodeStoresSeamBoom }
		if _, _, _, err := rt.source(); !errors.Is(err, errCodeStoresSeamBoom) {
			t.Fatalf("err = %v, want the handler error", err)
		}
	})
}

// TestBuildCodeStoresHandlerMountsNothing pins the base mux: with
// no lane leaves yet it mounts nothing and answers 404.
func TestBuildCodeStoresHandlerMountsNothing(t *testing.T) {
	t.Parallel()

	handler, err := buildCodeStoresHandler(&codeStores{})
	if err != nil || handler == nil {
		t.Fatalf("buildCodeStoresHandler = (%v, %v), want the empty mux", handler, err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v0/code/bundles", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("empty mux = %d, want 404 until the lane leaves mount", rec.Code)
	}
}

// TestApplyCodeStoresComputeFlagOffOpensNothing pins the any-lane
// gate: OFF everywhere never calls source, and ON wires the mux
// (or logs the missing pieces) exactly once.
func TestApplyCodeStoresComputeFlagOffOpensNothing(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	called := &atomic.Int32{}
	source := func() (http.Handler, *codeStores, []string, error) {
		called.Add(1)
		return http.NewServeMux(), &codeStores{}, nil, nil
	}
	if err := applyCodeStoresCompute(srv, bootEnv(nil), source, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("flag-off apply = %v, want nil without calling source", err)
	}
	if called.Load() != 0 {
		t.Fatal("flag-off must never call source")
	}

	// One flag ON wires the mux once.
	srvOn := api.NewServer("http://core.invalid", "key")
	env := bootEnv(map[string]string{api.CodeBundlesComputeEnvVar: "1"})
	if err := applyCodeStoresCompute(srvOn, env, source, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("flag-on apply = %v", err)
	}
	if called.Load() != 1 {
		t.Fatalf("source calls = %d, want exactly 1", called.Load())
	}

	// Refusals surface wrapped.
	srvErr := api.NewServer("http://core.invalid", "key")
	failing := func() (http.Handler, *codeStores, []string, error) {
		return nil, nil, nil, errCodeStoresSeamBoom
	}
	if err := applyCodeStoresCompute(srvErr, env, failing, slog.New(slog.DiscardHandler)); !errors.Is(err, errCodeStoresSeamBoom) {
		t.Fatalf("err = %v, want the wrapped source error", err)
	}

	// A missing piece logs and keeps the boot going.
	srvMissing := api.NewServer("http://core.invalid", "key")
	var buf bytes.Buffer
	degraded := func() (http.Handler, *codeStores, []string, error) {
		return http.NewServeMux(), &codeStores{}, []string{"content pool (x)"}, nil
	}
	if err := applyCodeStoresCompute(srvMissing, env, degraded, slog.New(slog.NewTextHandler(&buf, nil))); err != nil {
		t.Fatalf("degraded apply = %v, want nil with the missing line", err)
	}
	if !strings.Contains(buf.String(), "code stores compute is on but the lane is unconfigured") {
		t.Fatalf("logs lack the missing line:\n%s", buf.String())
	}
}
