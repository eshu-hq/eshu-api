// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Code-flow reader runtime seams (eshu-hq/eshu-api#383): the nil-logger
// default, the telemetry reuse order (auth library, then mutation
// runtime, then collector-failure reader, then supply-chain reader),
// and the boot refusals — invalid configuration, telemetry build,
// connect-failure registration, pool open, DB-stats registration, the
// probe-failure missing piece, and the handler build. Mirrors the
// supply-chain reader seam suite
// (TestSupplyChainReaderBootRefusals,
// TestSupplyChainReaderReusesBootTelemetry).

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// errCodeFlowSeamBoom is the fixed seam failure the boot-refusal legs feed.
var errCodeFlowSeamBoom = errors.New("code-flow seam refused")

// TestNewCodeFlowReaderRuntimeDefaultsNilLog pins the logger default:
// a nil log still wires the production seams and the pool opens.
func TestNewCodeFlowReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newCodeFlowReaderRuntime(b, srv, codeFlowEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.probe == nil || rt.open == nil || rt.newHandler == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production probe, open, handler, and telemetry seams")
	}
	rt.probe = (&readerProbeCalls{}).wrap(fixedProbe(compatibleReport, nil))
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	handler, missing, err := rt.source()
	if err != nil || len(missing) != 0 || handler == nil {
		t.Fatalf("source = (%v, %v, %v), want a handler with a pool", handler, missing, err)
	}
}

// TestCodeFlowReaderReusesBootTelemetry pins the telemetry order: the
// auth library's providers, else the mutation runtime's, else the
// collector-failure reader's, else the supply-chain reader's; reuse
// records no telemetry closer of its own and never builds a second
// owned set.
func TestCodeFlowReaderReusesBootTelemetry(t *testing.T) {
	t.Parallel()

	for name, attach := range map[string]func(*boot, *telemetry){
		"auth library":     func(b *boot, tel *telemetry) { b.libraryAuth = &libraryAuth{telemetry: tel} },
		"mutation runtime": func(b *boot, tel *telemetry) { b.adminMutation = &adminMutationRuntime{tel: tel} },
		"collector reader": func(b *boot, tel *telemetry) { b.collectorFailureReader = &collectorFailureReaderRuntime{tel: tel} },
		"supply reader":    func(b *boot, tel *telemetry) { b.supplyChainReader = &supplyChainReaderRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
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
			handler, missing, err := rt.source()
			if err != nil || handler == nil || len(missing) != 0 || built {
				t.Fatalf("source = (%v, %v, %v), built %v: want reuse of the attached telemetry", handler, missing, err, built)
			}
			for _, c := range b.pools {
				if c.name == otelProvidersCloser {
					t.Fatal("reused telemetry must not record its own closer")
				}
			}
			var out bytes.Buffer
			tel.writeMetrics(&out)
			if !strings.Contains(out.String(), `pool="code_flow_read"`) {
				t.Fatal("the reader pool gauges must register on the reused providers")
			}
		})
	}
}

// TestCodeFlowReaderBootRefusals pins that seam failures refuse the
// boot: an invalid configuration (no pool opens), a telemetry build
// error (wrapping the otel providers failure), a duplicate
// connect-failure registration, a pool open error, and a duplicate
// DB-stats registration.
func TestCodeFlowReaderBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("invalid config", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(map[string]string{
			codeflowread.DSNEnv: "", codeflowread.MaxConnsEnv: "4",
		}))
		_, _, err := rt.source()
		if err == nil || !strings.Contains(err.Error(), codeflowread.MaxConnsEnv) || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want the configuration refusal before any open", err, opens.Load())
		}
	})

	t.Run("telemetry", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errCodeFlowSeamBoom }
		_, _, err := rt.source()
		if !errors.Is(err, errCodeFlowSeamBoom) || !strings.Contains(err.Error(), "otel providers") || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want the wrapped telemetry error before any open", err, opens.Load())
		}
	})

	t.Run("open", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		rt.open = func(codeflowread.Config, codeflowread.OpenOptions) (*sql.DB, error) { return nil, errCodeFlowSeamBoom }
		if _, _, err := rt.source(); !errors.Is(err, errCodeFlowSeamBoom) {
			t.Fatalf("err = %v, want the open error", err)
		}
	})

	t.Run("connect failures registered twice", func(t *testing.T) {
		t.Parallel()

		rt, b, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		if _, err := tel.providers.RegisterConnectFailures(codeflowread.PoolName, codeflowread.ConnectReasons()); err != nil {
			t.Fatal(err)
		}
		b.adminMutation = &adminMutationRuntime{tel: tel}
		if _, _, err := rt.source(); err == nil || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want a duplicate connect-failure registration to refuse the boot", err, opens.Load())
		}
	})

	t.Run("db stats registered twice", func(t *testing.T) {
		t.Parallel()

		rt, b, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		cfg, err := codeflowread.LoadConfig(codeFlowEnv(nil))
		if err != nil {
			t.Fatal(err)
		}
		db, err := codeflowread.Open(cfg, codeflowread.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := tel.providers.RegisterDBStats(codeflowread.PoolName, db); err != nil {
			t.Fatal(err)
		}
		b.adminMutation = &adminMutationRuntime{tel: tel}
		if _, _, err := rt.source(); err == nil {
			t.Fatal("a duplicate db-stats registration must refuse the boot")
		}
	})
}

// TestCodeFlowReaderMissingDSNHandlerError pins the missing-DSN
// handler leg: with no DSN, a handler build failure refuses the boot
// instead of serving an empty lane.
func TestCodeFlowReaderMissingDSNHandlerError(t *testing.T) {
	t.Parallel()

	rt, _, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(map[string]string{codeflowread.DSNEnv: ""}))
	rt.newHandler = func(*sql.DB) (http.Handler, error) { return nil, errCodeFlowSeamBoom }
	if _, _, err := rt.source(); !errors.Is(err, errCodeFlowSeamBoom) || opens.Load() != 0 {
		t.Fatalf("err = %v (opens %d), want the handler error with no pool opened", err, opens.Load())
	}
}

// TestCodeFlowReaderProbeFailureIsMissing pins the failed-probe legs:
// an incompatible verdict leaves one missing piece naming the role
// over the nil-reader mount (the pool still opens and stays on the
// drain), and a handler build failure on that branch refuses the boot.
func TestCodeFlowReaderProbeFailureIsMissing(t *testing.T) {
	t.Parallel()

	incompatible := coreserve.AdminMutationSchemaReport{
		LedgerRead: true,
		Findings: []coreserve.AdminMutationSchemaFinding{
			{Kind: coreserve.AdminMutationFindingPrivilegeMissing, Schema: "public", Relation: "fact_records", Column: "payload"},
		},
	}
	rt, b, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
	rt.probe = fixedProbe(incompatible, nil)
	handler, missing, err := rt.source()
	if err != nil || handler == nil || len(missing) != 1 || !strings.Contains(missing[0], codeFlowProbeRole) {
		t.Fatalf("source = (%v, %v, %v), want one missing probe piece naming the role", handler, missing, err)
	}
	if rt.db == nil {
		t.Fatal("the pool must still open and record its closer on a failed probe")
	}
	if got := strings.Join(closerNames(b), ","); !strings.Contains(got, codeFlowReadPoolCloser) {
		t.Fatalf("closers = %s, want the opened pool recorded for the drain", got)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/cfg-summary", strings.NewReader(`{"repo_id":"repository:r1"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context())))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code-flow store is unavailable") {
		t.Fatalf("probe-failure mount = %d %s, want core's 503 over the nil reader", rec.Code, rec.Body.String())
	}

	t.Run("handler error", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		rt.probe = fixedProbe(incompatible, nil)
		rt.newHandler = func(*sql.DB) (http.Handler, error) { return nil, errCodeFlowSeamBoom }
		if _, _, err := rt.source(); !errors.Is(err, errCodeFlowSeamBoom) {
			t.Fatalf("err = %v, want the nil-reader handler error", err)
		}
	})
}

// TestCodeFlowReaderHandlerBuildLegs pins the wired-handler legs: a
// handler build error over the open pool refuses the boot, and a
// mount that returns no handler leaves the explicit missing piece
// instead of serving a nil lane.
func TestCodeFlowReaderHandlerBuildLegs(t *testing.T) {
	t.Parallel()

	t.Run("build error", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		rt.newHandler = func(*sql.DB) (http.Handler, error) { return nil, errCodeFlowSeamBoom }
		if _, _, err := rt.source(); !errors.Is(err, errCodeFlowSeamBoom) || opens.Load() != 1 {
			t.Fatalf("err = %v (opens %d), want the handler error after the pool opened", err, opens.Load())
		}
	})

	t.Run("no handler", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		rt.newHandler = func(*sql.DB) (http.Handler, error) { return nil, nil }
		handler, missing, err := rt.source()
		if err != nil || handler != nil || len(missing) != 1 || !strings.Contains(missing[0], "mount returned none") {
			t.Fatalf("source = (%v, %v, %v), want the missing handler piece", handler, missing, err)
		}
	})
}

// TestBuildCodeFlowCfgSummaryHandlerMountsOverReader pins the handler
// build over a live reader pool: the mount wires core's reader and
// answers the canonical selector locally. (The mount-error return is
// unreachable in production: MountCodeFlowCfgSummary fails only on a
// nil mux and the build always passes a fresh one.)
func TestBuildCodeFlowCfgSummaryHandlerMountsOverReader(t *testing.T) {
	t.Parallel()

	d := &cfgScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	handler, err := buildCodeFlowCfgSummaryHandler(db)
	if err != nil || handler == nil {
		t.Fatalf("buildCodeFlowCfgSummaryHandler(db) = (%v, %v), want the mounted handler", handler, err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/cfg-summary", strings.NewReader(`{"repo_id":"repository:r1"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context())))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"functions"`) || d.queries.Load() != 1 {
		t.Fatalf("reader mount = %d %s (statements %d), want core's local 200 from one statement", rec.Code, rec.Body.String(), d.queries.Load())
	}
}
