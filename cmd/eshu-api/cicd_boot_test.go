// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/cicdread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const cicdReaderDSN = "postgres://cicd_role:pw@127.0.0.1:1/eshu?sslmode=disable"

var errCICDSeamBoom = errors.New("cicd reader seam boom")

type countingCICDSource struct {
	calls   int
	reader  *cicdReader
	missing []string
	err     error
}

func (c *countingCICDSource) source() (*cicdReader, []string, error) {
	c.calls++
	return c.reader, c.missing, c.err
}

func cicdEnv(extra map[string]string) map[string]string {
	vars := map[string]string{
		api.CICDComputeEnvVar: "true",
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

func cicdReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{cicdread.DSNEnv: cicdReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return bootEnv(vars)
}

func newTestCICDReaderRuntime(t *testing.T, getenv func(string) string) (*cicdReaderRuntime, *boot, *bytes.Buffer, *atomic.Int32) {
	t.Helper()
	b := &boot{}
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	srv := api.NewServer("http://core.invalid", "key")
	rt := newCICDReaderRuntime(b, srv, getenv, log)
	var opens atomic.Int32
	rt.open = func(cfg cicdread.Config, _ cicdread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return statusFakePool(t, cfg.MaxConns()), nil
	}
	rt.probe = func(context.Context, *sql.DB) (cicdread.Report, error) {
		return cicdread.Report{Verdict: cicdread.VerdictCompatible}, nil
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, &logs, &opens
}

func TestCICDRequestBudgetUnderServerWriteTimeout(t *testing.T) {
	t.Parallel()
	if api.CICDRequestBudget >= serverWriteTimeout {
		t.Fatalf("api.CICDRequestBudget = %v >= serverWriteTimeout %v", api.CICDRequestBudget, serverWriteTimeout)
	}
}

func TestApplyCICDComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()
	vars := cicdEnv(nil)
	vars[api.CICDComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	src := &countingCICDSource{reader: &cicdReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyCICDCompute(srv, env.get, "key", src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.CICDComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if src.calls != 0 {
		t.Errorf("OFF touched reader source: calls=%d", src.calls)
	}
}

func TestApplyCICDComputeNoAPIKeyStaysUnmounted(t *testing.T) {
	t.Parallel()
	get := bootEnv(cicdEnv(nil))
	src := &countingCICDSource{}
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	if err := applyCICDCompute(srv, get, "", src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want boot with lane unmounted", err)
	}
	if !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want missing enforcement source line", logs.String())
	}
	if src.calls != 0 {
		t.Errorf("no-apiKey boot must not call reader source; calls=%d", src.calls)
	}
}

func TestApplyCICDComputeMissingReaderAndErrors(t *testing.T) {
	t.Parallel()
	vars := map[string]string{api.CICDComputeEnvVar: "true"}

	t.Run("nil source answers local 503", func(t *testing.T) {
		t.Parallel()
		var logs bytes.Buffer
		srv := api.NewServer("http://core.invalid", "key")
		if err := applyCICDCompute(srv, bootEnv(vars), "key", nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
			t.Fatalf("nil source must not refuse boot: %v", err)
		}
		if !strings.Contains(logs.String(), `"db_ready":false`) || !strings.Contains(logs.String(), `"library":false`) {
			t.Errorf("logs = %s, want db_ready=false library=false", logs.String())
		}
		h := srv.Handler(api.DefaultV0Sunset)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/ci-cd/run-correlations?repository_id=payments&limit=10", nil)
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want local 503", rec.Code)
		}
	})

	t.Run("reader error refuses boot", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.invalid", "key")
		errSrc := &countingCICDSource{err: errCICDSeamBoom}
		if err := applyCICDCompute(srv, bootEnv(vars), "key", errSrc.source, nil); !errors.Is(err, errCICDSeamBoom) {
			t.Fatalf("reader error = %v, want wrapped %v", err, errCICDSeamBoom)
		}
	})

	t.Run("nil DB reader with empty missing reports missing", func(t *testing.T) {
		t.Parallel()
		nilDBSrc := &countingCICDSource{reader: &cicdReader{}}
		_, missing, err := cicdLaneReader(nilDBSrc.source)
		if err != nil || len(missing) == 0 {
			t.Fatalf("nil DB reader = (%v, %v), want missing report", missing, err)
		}
	})
}

func TestApplyCICDComputeReadyWiresLibrary(t *testing.T) {
	t.Parallel()
	vars := map[string]string{api.CICDComputeEnvVar: "true"}
	db := statusFakePool(t, 2)
	src := &countingCICDSource{reader: &cicdReader{DB: db}}
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyCICDCompute(srv, bootEnv(vars), "key", src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ready apply: %v", err)
	}
	if !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), `"library":true`) {
		t.Errorf("logs = %s, want db_ready=true library=true", logs.String())
	}
}

func TestBuildCICDMuxRequiresDBAndShieldsEnv(t *testing.T) {
	t.Parallel()
	if _, err := buildCICDMuxForFlag(bootEnv(nil), "key", nil, nil, nil, api.CICDComputeEnvVar); err == nil {
		t.Fatal("nil db must be refused by buildCICDMuxForFlag")
	}
	if got := cicdGateGetenv()("ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER"); got != "" {
		t.Errorf("cicdGateGetenv returned %q, want empty allowlist", got)
	}
	mux, err := buildCICDMuxForFlag(bootEnv(nil), "key", statusFakePool(t, 2), nil, slog.New(slog.DiscardHandler), api.CICDComputeEnvVar)
	if err != nil || mux == nil {
		t.Fatalf("buildCICDMuxForFlag(valid DB) = (%v, %v)", mux, err)
	}
}

func TestCICDReaderRuntimeBuildMemoizeCloserAndWave5State(t *testing.T) {
	t.Parallel()
	rt, b, logs, opens := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
	r1, m1, err := rt.source()
	if err != nil || len(m1) != 0 || r1 == nil || r1.DB == nil {
		t.Fatalf("source() = (%v, %v, %v), want ready reader", r1, m1, err)
	}
	r2, _, _ := rt.source()
	if r1 != r2 || opens.Load() != 1 {
		t.Errorf("source() not memoized: same=%v opens=%d", r1 == r2, opens.Load())
	}
	if !strings.Contains(logs.String(), "cicd schema probe passed") {
		t.Errorf("logs = %s, want probe passed", logs.String())
	}
	foundCloser := false
	for _, c := range b.closers() {
		if c.name == cicdReadPoolCloser {
			foundCloser = true
		}
	}
	if !foundCloser {
		t.Errorf("closers missing %q", cicdReadPoolCloser)
	}
	if b.wave5Telemetry == nil {
		t.Error("wave5Telemetry not populated when cicd owns OTEL providers")
	}
	if len(b.wave5PrimaryPools) != 1 || b.wave5PrimaryPools[0] != (primaryLineTerm{name: cicdProbeRole, conns: cicdread.DefaultMaxConns}) {
		t.Errorf("wave5PrimaryPools = %+v, want [{%s %d}]", b.wave5PrimaryPools, cicdProbeRole, cicdread.DefaultMaxConns)
	}

	if nilLogRT := newCICDReaderRuntime(&boot{}, api.NewServer("http://core.invalid", "k"), bootEnv(nil), nil); nilLogRT.log == nil {
		t.Error("newCICDReaderRuntime(nil log) left log nil")
	}
}

func TestCICDReaderRuntimeAbsentDSNInvalidConfigAndProbeVerdicts(t *testing.T) {
	t.Parallel()
	rt, _, _, opens := newTestCICDReaderRuntime(t, bootEnv(nil))
	r, missing, err := rt.source()
	if err != nil || r != nil || len(missing) != 1 || opens.Load() != 0 {
		t.Fatalf("absent DSN = (%v, %v, %v, opens=%d), want 1 missing and 0 opens", r, missing, err, opens.Load())
	}

	rtBadCfg, _, _, badOpens := newTestCICDReaderRuntime(t, bootEnv(map[string]string{cicdread.MaxConnsEnv: "4"}))
	if _, _, err := rtBadCfg.source(); err == nil || badOpens.Load() != 0 {
		t.Fatalf("invalid config = (%v, opens=%d), want error and 0 opens", err, badOpens.Load())
	}

	rtInc, _, logsInc, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
	rtInc.probe = func(context.Context, *sql.DB) (cicdread.Report, error) {
		return cicdread.Report{Verdict: cicdread.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil
	}
	r, missing, err = rtInc.source()
	if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "fact_records.payload") {
		t.Fatalf("incompatible probe = (%v, %v, %v)", r, missing, err)
	}
	if !strings.Contains(logsInc.String(), "cicd schema probe did not pass") {
		t.Errorf("logs = %s, want warn log", logsInc.String())
	}

	rtFail, _, logsFail, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
	rtFail.probe = func(context.Context, *sql.DB) (cicdread.Report, error) {
		return cicdread.Report{}, errCICDSeamBoom
	}
	r, missing, err = rtFail.source()
	if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "failed (reason=") {
		t.Fatalf("failed probe = (%v, %v, %v)", r, missing, err)
	}
	if !strings.Contains(logsFail.String(), "cicd schema probe failed") {
		t.Errorf("logs = %s, want probe failed warn log", logsFail.String())
	}
}

func TestCICDReaderPrimaryLineBoundary(t *testing.T) {
	t.Parallel()
	share := poolbudget.PrimaryPerReplicaShare()
	if share != 124 {
		t.Fatalf("PrimaryPerReplicaShare = %d, want 124", share)
	}
	rtPass, bPass, _, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(map[string]string{cicdread.MaxConnsEnv: "2"}))
	bPass.servicesReader = &servicesReaderRuntime{db: statusFakePool(t, share-2)}
	if r, m, err := rtPass.source(); err != nil || len(m) != 0 || r == nil {
		t.Fatalf("122+2 = 124 must pass: (%v, %v, %v)", r, m, err)
	}

	rtRefuse, bRefuse, _, opens := newTestCICDReaderRuntime(t, cicdReaderEnv(map[string]string{cicdread.MaxConnsEnv: "3"}))
	bRefuse.servicesReader = &servicesReaderRuntime{db: statusFakePool(t, share-2)}
	if _, _, err := rtRefuse.source(); err == nil || !strings.Contains(err.Error(), "services reader 122 + cicd reader 3") {
		t.Fatalf("122+3 = 125 err = %v, want primary-line refusal naming services reader 122 + cicd reader 3", err)
	}
	if opens.Load() != 0 || len(bRefuse.wave5PrimaryPools) != 0 {
		t.Errorf("budget refusal must happen before opening pool; opens=%d pools=%v", opens.Load(), bRefuse.wave5PrimaryPools)
	}
}

func TestCICDReaderTelemetryReuse(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		seed func(*boot, *telemetry)
	}{
		{"servicesReader", func(b *boot, tel *telemetry) { b.servicesReader = &servicesReaderRuntime{tel: tel} }},
		{"wave5Telemetry", func(b *boot, tel *telemetry) { b.wave5Telemetry = tel }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
			existing, err := telemetryBuilder(bootEnv(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("telemetryBuilder: %v", err)
			}
			t.Cleanup(func() { existing.shutdown(context.Background()) })
			tc.seed(b, existing)
			builtNew := false
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
				builtNew = true
				return nil, fmt.Errorf("should reuse existing telemetry")
			}
			if r, m, err := rt.source(); err != nil || len(m) != 0 || r == nil || builtNew {
				t.Fatalf("reuse telemetry = (%v, %v, %v, builtNew=%v), want reuse", r, m, err, builtNew)
			}
		})
	}
}

func TestCICDReaderRuntimeOpenAndTelemetryErrors(t *testing.T) {
	t.Parallel()
	rtTel, _, _, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
	rtTel.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		return nil, errCICDSeamBoom
	}
	if _, _, err := rtTel.source(); !errors.Is(err, errCICDSeamBoom) {
		t.Fatalf("telemetry error = %v, want wrapped boom", err)
	}

	rtOpen, _, _, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
	rtOpen.open = func(cicdread.Config, cicdread.OpenOptions) (*sql.DB, error) {
		return nil, errCICDSeamBoom
	}
	if _, _, err := rtOpen.source(); !errors.Is(err, errCICDSeamBoom) {
		t.Fatalf("open error = %v, want wrapped boom", err)
	}

	rtRealHook, _, _, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
	var sawConnector bool
	rtRealHook.open = func(cfg cicdread.Config, opts cicdread.OpenOptions) (*sql.DB, error) {
		if opts.Connector != nil {
			if wrapped := opts.Connector(nil); wrapped != nil {
				sawConnector = true
			}
		}
		return statusFakePool(t, cfg.MaxConns()), nil
	}
	if _, _, err := rtRealHook.source(); err != nil || !sawConnector {
		t.Fatalf("connector hook: err=%v sawConnector=%v", err, sawConnector)
	}
}

func TestApplyCICDComputeRejectsNonProductionProfile(t *testing.T) {
	t.Parallel()
	srv := api.NewServer("http://core.invalid", "k")
	getenv := bootEnv(map[string]string{
		api.CICDComputeEnvVar: "1",
		g2PureQueryProfileEnv: "local_lightweight",
	})
	err := applyCICDCompute(srv, getenv, "k", nil, slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("applyCICDCompute(non-production profile) err = %v, want %s refusal", err, g2PureQueryProfileEnv)
	}
}
