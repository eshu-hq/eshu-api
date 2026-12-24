// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const servicesReaderDSN = "postgres://services_role:pw@127.0.0.1:1/eshu?sslmode=disable"

var errServicesSeamBoom = errors.New("services reader seam boom")

type countingServicesSource struct {
	calls   int
	reader  *servicesReader
	missing []string
	err     error
}

func (c *countingServicesSource) source() (*servicesReader, []string, error) {
	c.calls++
	return c.reader, c.missing, c.err
}

func servicesEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	if _, ok := vars[pgpools.ReadDSNEnv]; !ok {
		vars[pgpools.ReadDSNEnv] = servicesReaderDSN
	}
	return vars
}

func servicesReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: servicesReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return bootEnv(vars)
}

func newTestServicesReaderRuntime(t *testing.T, getenv func(string) string) (*servicesReaderRuntime, *boot, *bytes.Buffer, *atomic.Int32) {
	t.Helper()
	b := &boot{}
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	srv := api.NewServer("key")
	rt := newServicesReaderRuntime(b, srv, getenv, log)
	var opens atomic.Int32
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, &logs, &opens
}

func TestServicesRequestBudgetUnderServerWriteTimeout(t *testing.T) {
	t.Parallel()
	if api.ServicesRequestBudget >= serverWriteTimeout {
		t.Fatalf("api.ServicesRequestBudget = %v >= serverWriteTimeout %v", api.ServicesRequestBudget, serverWriteTimeout)
	}
}

func TestApplyServicesComputeAbsentStoresReadsOnlyPresenceKeys(t *testing.T) {
	t.Parallel()
	env := &recordingEnv{vars: map[string]string{}}
	graph := newGraphReadRuntime(&boot{}, env.get)
	src := &countingServicesSource{reader: &servicesReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("key")
	if err := applyServicesCompute(srv, env.get, "key", graph, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("absent stores: err = %v", err)
	}
	for key := range env.keys() {
		if key != graphread.EnvURI && key != pgpools.ReadDSNEnv {
			t.Errorf("absent stores read %q; only %s and %s may be read", key, graphread.EnvURI, pgpools.ReadDSNEnv)
		}
	}
	if graph.loadBuilt || graph.source != nil || src.calls != 0 {
		t.Errorf("absent stores touched stores: loadBuilt=%v graph=%v srcCalls=%d", graph.loadBuilt, graph.source != nil, src.calls)
	}
}

func TestApplyServicesComputeNoAPIKeyStaysUnmounted(t *testing.T) {
	t.Parallel()
	get := bootEnv(servicesEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("")
	if err := applyServicesCompute(srv, get, "", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want boot with lane unmounted", err)
	}
	if !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want missing enforcement source line", logs.String())
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("no-apiKey boot must not touch graph")
	}
}

func TestApplyServicesComputeInvalidGraphConfigRefusesBoot(t *testing.T) {
	t.Parallel()
	vars := servicesEnv(map[string]string{graphread.EnvURI: ":::bogus:::"})
	graph := newGraphReadRuntime(&boot{}, bootEnv(vars))
	src := &countingServicesSource{}
	srv := api.NewServer("key")
	if err := applyServicesCompute(srv, bootEnv(vars), "key", graph, src.source, nil); err == nil {
		t.Fatal("invalid graph URI must refuse boot")
	}
	if src.calls != 0 {
		t.Errorf("invalid graph must fail before asking PG reader; srcCalls=%d", src.calls)
	}
}

func TestApplyServicesComputePartialReadinessAnswersLocal503(t *testing.T) {
	t.Parallel()
	// Graph absent, DB ready -> library stays nil, all 4 routes answer local 503.
	vars := map[string]string{pgpools.ReadDSNEnv: servicesReaderDSN}
	graph := newGraphReadRuntime(&boot{}, bootEnv(vars))
	src := &countingServicesSource{reader: &servicesReader{DB: statusFakePool(t, 2)}}
	var logs bytes.Buffer
	srv := api.NewServer("key")
	if err := applyServicesCompute(srv, bootEnv(vars), "key", graph, src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("absent graph must not refuse boot: %v", err)
	}
	if !strings.Contains(logs.String(), `"graph_ready":false`) || !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want graph_ready=false db_ready=true library=false", logs.String())
	}
	h := srv.Handler(api.DefaultV0Sunset)
	req := httptest.NewRequest(http.MethodGet, "/api/v0/services/payments/context", nil)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want local 503", rec.Code)
	}
}

func TestApplyServicesComputeMissingReaderAndErrors(t *testing.T) {
	t.Parallel()
	// Nil source -> missing piece, no refusal.
	vars := map[string]string{pgpools.ReadDSNEnv: servicesReaderDSN}
	graph := newGraphReadRuntime(&boot{}, bootEnv(vars))
	var logs bytes.Buffer
	srv := api.NewServer("key")
	if err := applyServicesCompute(srv, bootEnv(vars), "key", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("nil source must not refuse boot: %v", err)
	}
	if !strings.Contains(logs.String(), `"db_ready":false`) {
		t.Errorf("logs = %s, want db_ready=false", logs.String())
	}

	// Reader error refuses boot.
	errSrc := &countingServicesSource{err: errServicesSeamBoom}
	if err := applyServicesCompute(srv, bootEnv(vars), "key", graph, errSrc.source, nil); !errors.Is(err, errServicesSeamBoom) {
		t.Fatalf("reader error = %v, want wrapped %v", err, errServicesSeamBoom)
	}

	// Source returning nil DB with empty missing list reports missing.
	nilDBSrc := &countingServicesSource{reader: &servicesReader{}}
	_, missing, err := servicesLaneReader(nilDBSrc.source)
	if err != nil || len(missing) == 0 {
		t.Fatalf("nil DB reader = (%v, %v), want missing report", missing, err)
	}
}

func TestBuildServicesMuxRequiresBothStoresAndShieldsEnv(t *testing.T) {
	t.Parallel()
	if _, err := buildServicesMuxForFlag(bootEnv(nil), "key", nil, nil, nil, nil, "services"); err == nil {
		t.Fatal("nil stores must be refused by buildServicesMuxForFlag")
	}
	if got := servicesGateGetenv()("ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER"); got != "" {
		t.Errorf("servicesGateGetenv returned %q, want empty allowlist", got)
	}
}

func TestServicesReaderRuntimeBuildMemoizeAndCloser(t *testing.T) {
	t.Parallel()
	rt, b, _, opens := newTestServicesReaderRuntime(t, servicesReaderEnv(nil))
	r1, m1, err := rt.source()
	if err != nil || len(m1) != 0 || r1 == nil || r1.DB == nil {
		t.Fatalf("source() = (%v, %v, %v), want ready reader", r1, m1, err)
	}
	r2, _, _ := rt.source()
	if r1 != r2 {
		t.Errorf("source() not memoized: same=%v opens=%d", r1 == r2, opens.Load())
	}
	foundCloser := false
	for _, c := range b.closers() {
		if c.name == otelProvidersCloser {
			foundCloser = true
		}
	}
	if !foundCloser {
		t.Errorf("closers missing %q", otelProvidersCloser)
	}
}

func TestServicesReaderRuntimeAbsentDSNAndProbeVerdicts(t *testing.T) {
	t.Parallel()
	// Absent DSN reports missing without opening.
	rt, _, _, opens := newTestServicesReaderRuntime(t, bootEnv(nil))
	r, missing, err := rt.source()
	if err != nil || r != nil || len(missing) != 1 || opens.Load() != 0 {
		t.Fatalf("absent DSN = (%v, %v, %v, opens=%d), want 1 missing and 0 opens", r, missing, err, opens.Load())
	}

	// Probe incompatible reports missing.
	rtInc, bInc, _, _ := newTestServicesReaderRuntime(t, servicesReaderEnv(nil))
	stagedBootPG(bInc, stagedPGReadUnready(t, []string{"schema probe for the read role: incompatible (missing: fact_records.source_uri)"}))
	r, missing, err = rtInc.source()
	if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "fact_records.source_uri") {
		t.Fatalf("incompatible probe = (%v, %v, %v)", r, missing, err)
	}

	// Probe query failure reports failed reason without refusing boot.
	rtFail, bFail, _, _ := newTestServicesReaderRuntime(t, servicesReaderEnv(nil))
	stagedBootPG(bFail, stagedPGReadUnready(t, []string{"schema probe for the read role: failed (reason=failed)"}))
	r, missing, err = rtFail.source()
	if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "failed (reason=") {
		t.Fatalf("failed probe = (%v, %v, %v)", r, missing, err)
	}
}

func TestServicesReaderTelemetryReuseFromCompare(t *testing.T) {
	t.Parallel()
	rt, b, _, _ := newTestServicesReaderRuntime(t, servicesReaderEnv(nil))
	existing, err := telemetryBuilder(bootEnv(nil), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("telemetryBuilder: %v", err)
	}
	t.Cleanup(func() { existing.shutdown(context.Background()) })
	b.compareReader = &compareReaderRuntime{tel: existing}
	builtNew := false
	rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		builtNew = true
		return nil, fmt.Errorf("should reuse compareReader telemetry")
	}
	if r, m, err := rt.source(); err != nil || len(m) != 0 || r == nil || builtNew {
		t.Fatalf("reuse telemetry = (%v, %v, %v, builtNew=%v), want reuse", r, m, err, builtNew)
	}
}

func TestServicesReaderRuntimeOpenAndTelemetryErrors(t *testing.T) {
	t.Parallel()
	// Telemetry build error refuses boot.
	rtTel, _, _, _ := newTestServicesReaderRuntime(t, servicesReaderEnv(nil))
	rtTel.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		return nil, errServicesSeamBoom
	}
	if _, _, err := rtTel.source(); !errors.Is(err, errServicesSeamBoom) {
		t.Fatalf("telemetry error = %v, want wrapped boom", err)
	}
}

func TestApplyServicesComputeRejectsNonProductionProfile(t *testing.T) {
	t.Parallel()
	srv := api.NewServer("k")
	getenv := bootEnv(map[string]string{
		pgpools.ReadDSNEnv:    servicesReaderDSN,
		g2PureQueryProfileEnv: "local_lightweight",
	})
	err := applyServicesCompute(srv, getenv, "k", &graphReadRuntime{}, nil, slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("applyServicesCompute(non-production profile) err = %v, want %s refusal", err, g2PureQueryProfileEnv)
	}
}
