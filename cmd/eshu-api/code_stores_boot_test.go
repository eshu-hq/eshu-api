// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
)

// errCodeStoresSeamBoom is the fixed seam failure the boot-refusal legs feed.
var errCodeStoresSeamBoom = errors.New("code stores seam refused")

// codeStoresEnv is a code-stores environment with overrides: the
// content DSN plus a loopback Neo4j env the lazy driver open
// accepts without dialing.
func codeStoresEnv(extra map[string]string) func(string) string {
	vars := map[string]string{
		pgpools.ReadDSNEnv:    readerDSN,
		"ESHU_GRAPH_BACKEND":  "neo4j",
		"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
		"ESHU_NEO4J_USERNAME": "neo4j",
		"ESHU_NEO4J_PASSWORD": "test",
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
	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newCodeStoresRuntime(b, srv, getenv, log)
	calls := &readerProbeCalls{}
	contentOpens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	graphOpens := &atomic.Int32{}
	openGraph := rt.openGraph
	rt.openGraph = func(ctx context.Context, getenv func(string) string, log *slog.Logger) (*localquery.CodeGraph, error) {
		graphOpens.Add(1)
		return openGraph(ctx, getenv, log)
	}
	verifies := &atomic.Int32{}
	rt.verifyGraph = func(context.Context, *localquery.CodeGraph) error {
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

	rt, b, logs, _, _, graphOpens, verifies := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
	handler, stores, missing, err := rt.source()
	if err != nil || len(missing) != 0 || handler == nil || stores == nil {
		t.Fatalf("source = (%v, %v, %v, %v), want a handler over full stores", handler, stores, missing, err)
	}
	if stores.graph == nil || stores.contentDB == nil {
		t.Fatal("wired stores must hold the graph handle and the content pool")
	}
	again, _, _, _ := rt.source()
	if graphOpens.Load() != 1 || verifies.Load() != 1 {
		t.Fatalf("opens graph %d verifies %d, want one memoized build", graphOpens.Load(), verifies.Load())
	}
	if again != handler {
		t.Fatal("second source must return the memoized handler")
	}
	if got := strings.Join(closerNames(b), ","); len(b.closers()) != 2 || !strings.Contains(got, codeStoresGraphCloser) || !strings.Contains(got, otelProvidersCloser) {
		t.Fatalf("closers = %s, want the graph and the lane-owned telemetry on a staged boot", got)
	}
	if !strings.Contains(logs.String(), `"msg":"code stores graph configured","backend":"neo4j"`) {
		t.Fatalf("logs lack the graph configured line:\n%s", logs.String())
	}
}

// TestCodeStoresSourceWithoutDSNIsMissing pins the missing piece:
// no content pool opens, but the graph still opens and the empty
// mux attaches.
func TestCodeStoresSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, contentOpens, graphOpens, _ := newTestCodeStoresRuntime(t, codeStoresEnv(map[string]string{pgpools.ReadDSNEnv: ""}))
	handler, stores, missing, err := rt.source()
	if err != nil || handler == nil || stores == nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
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
	if got := strings.Join(closerNames(b), ","); strings.Contains(got, pgPoolsCloser) || !strings.Contains(got, codeStoresGraphCloser) {
		t.Fatalf("closers = %s, want the graph handle recorded for the drain (staged pool has none)", got)
	}
	if !strings.Contains(logs.String(), "code stores graph verify failed") {
		t.Fatalf("logs lack the verify-failure line:\n%s", logs.String())
	}
}

// TestNewCodeStoresRuntimeDefaultsNilLog pins the logger default:
// a nil log still wires the production seams.
func TestNewCodeStoresRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newCodeStoresRuntime(b, srv, codeStoresEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	for name, seam := range map[string]bool{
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
		})
	}
}

// TestCodeStoresBootRefusals pins that seam failures refuse the
// boot: an invalid content configuration, invalid graph env, a
// telemetry build error, a pool open error, and handler build
// legs — all before or without any open they precede.
func TestCodeStoresBootRefusals(t *testing.T) {
	t.Parallel()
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
	t.Run("handler build error", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, contentOpens, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
		rt.newHandler = func(*codeStores) (http.Handler, error) { return nil, errCodeStoresSeamBoom }
		if _, _, _, err := rt.source(); !errors.Is(err, errCodeStoresSeamBoom) {
			t.Fatalf("err = %v (opens %d), want the handler error", err, contentOpens.Load())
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

	rt, b, _, _, _, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
	stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: incompatible (missing: content_entities.source_cache)"}))
	handler, stores, missing, err := rt.source()
	if err != nil || handler == nil || stores == nil || len(missing) != 1 || !strings.Contains(missing[0], "incompatible") {
		t.Fatalf("source = (%v, %v, %v, %v), want one missing probe piece naming the verdict", handler, stores, missing, err)
	}
	if stores.contentDB != nil || stores.graph == nil {
		t.Fatal("the content pool must stay nil while the verified graph stays open on an unready boot")
	}
	if got := strings.Join(closerNames(b), ","); !strings.Contains(got, codeStoresGraphCloser) {
		t.Fatalf("closers = %s, want the graph recorded for the drain", got)
	}

	t.Run("handler error", func(t *testing.T) {
		t.Parallel()

		rt, b, _, _, _, _, _ := newTestCodeStoresRuntime(t, codeStoresEnv(nil))
		stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: incompatible (missing: content_entities.source_cache)"}))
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

	srv := api.NewServer("key")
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

	// Configured env wires the mux once.
	srvOn := api.NewServer("key")
	env := bootEnv(map[string]string{codeStoresGraphURIEnv: "bolt://127.0.0.1:1"})
	if err := applyCodeStoresCompute(srvOn, env, source, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("configured apply = %v", err)
	}
	if called.Load() != 1 {
		t.Fatalf("source calls = %d, want exactly 1", called.Load())
	}

	// Refusals surface wrapped.
	srvErr := api.NewServer("key")
	failing := func() (http.Handler, *codeStores, []string, error) {
		return nil, nil, nil, errCodeStoresSeamBoom
	}
	if err := applyCodeStoresCompute(srvErr, env, failing, slog.New(slog.DiscardHandler)); !errors.Is(err, errCodeStoresSeamBoom) {
		t.Fatalf("err = %v, want the wrapped source error", err)
	}

	// A missing piece logs and keeps the boot going.
	srvMissing := api.NewServer("key")
	var buf bytes.Buffer
	degraded := func() (http.Handler, *codeStores, []string, error) {
		return http.NewServeMux(), &codeStores{}, []string{"content pool (x)"}, nil
	}
	if err := applyCodeStoresCompute(srvMissing, env, degraded, slog.New(slog.NewTextHandler(&buf, nil))); err != nil {
		t.Fatalf("degraded apply = %v, want nil with the missing line", err)
	}
	if !strings.Contains(buf.String(), "code stores compute lane is unconfigured") {
		t.Fatalf("logs lack the missing line:\n%s", buf.String())
	}
}
