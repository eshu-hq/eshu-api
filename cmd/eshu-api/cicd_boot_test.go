// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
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
		pgpools.ReadDSNEnv: cicdReaderDSN,
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

func cicdReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: cicdReaderDSN}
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
	srv := api.NewServer("key")
	rt := newCICDReaderRuntime(b, srv, getenv, log)
	var opens atomic.Int32
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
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

func TestApplyCICDComputeAbsentDSNReadsOnlyDSN(t *testing.T) {
	t.Parallel()
	env := &recordingEnv{vars: map[string]string{}}
	src := &countingCICDSource{reader: &cicdReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("key")
	if err := applyCICDCompute(srv, env.get, "key", src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("absent DSN: err = %v", err)
	}
	for key := range env.keys() {
		if key != pgpools.ReadDSNEnv {
			t.Errorf("absent DSN read %q; only %s may be read", key, pgpools.ReadDSNEnv)
		}
	}
	if src.calls != 0 {
		t.Errorf("absent DSN touched reader source: calls=%d", src.calls)
	}
}

func TestApplyCICDComputeNoAPIKeyStaysUnmounted(t *testing.T) {
	t.Parallel()
	get := bootEnv(cicdEnv(nil))
	src := &countingCICDSource{}
	var logs bytes.Buffer
	srv := api.NewServer("")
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
	vars := map[string]string{pgpools.ReadDSNEnv: cicdReaderDSN}

	t.Run("nil source answers local 503", func(t *testing.T) {
		t.Parallel()
		var logs bytes.Buffer
		srv := api.NewServer("key")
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
		srv := api.NewServer("key")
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
	vars := map[string]string{pgpools.ReadDSNEnv: cicdReaderDSN}
	db := statusFakePool(t, 2)
	src := &countingCICDSource{reader: &cicdReader{DB: db}}
	var logs bytes.Buffer
	srv := api.NewServer("key")
	if err := applyCICDCompute(srv, bootEnv(vars), "key", src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ready apply: %v", err)
	}
	if !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), `"library":true`) {
		t.Errorf("logs = %s, want db_ready=true library=true", logs.String())
	}
}

func TestBuildCICDMuxRequiresDBAndShieldsEnv(t *testing.T) {
	t.Parallel()
	if _, err := buildCICDMuxForFlag(bootEnv(nil), "key", nil, nil, nil, "cicd"); err == nil {
		t.Fatal("nil db must be refused by buildCICDMuxForFlag")
	}
	if got := cicdGateGetenv()("ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER"); got != "" {
		t.Errorf("cicdGateGetenv returned %q, want empty allowlist", got)
	}
	mux, err := buildCICDMuxForFlag(bootEnv(nil), "key", statusFakePool(t, 2), nil, slog.New(slog.DiscardHandler), "cicd")
	if err != nil || mux == nil {
		t.Fatalf("buildCICDMuxForFlag(valid DB) = (%v, %v)", mux, err)
	}
}

func TestCICDReaderRuntimeBuildMemoizeCloserAndWave5State(t *testing.T) {
	t.Parallel()
	rt, b, _, opens := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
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
	if b.wave5Telemetry == nil {
		t.Error("wave5Telemetry not populated when cicd owns OTEL providers")
	}

	if nilLogRT := newCICDReaderRuntime(&boot{}, api.NewServer("k"), bootEnv(nil), nil); nilLogRT.log == nil {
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

	rtInc, bInc, _, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
	stagedBootPG(bInc, stagedPGReadUnready(t, []string{"schema probe for the read role: incompatible (missing: fact_records.payload)"}))
	r, missing, err = rtInc.source()
	if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "fact_records.payload") {
		t.Fatalf("incompatible probe = (%v, %v, %v)", r, missing, err)
	}

	rtFail, bFail, _, _ := newTestCICDReaderRuntime(t, cicdReaderEnv(nil))
	stagedBootPG(bFail, stagedPGReadUnready(t, []string{"schema probe for the read role: failed (reason=failed)"}))
	r, missing, err = rtFail.source()
	if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "failed (reason=") {
		t.Fatalf("failed probe = (%v, %v, %v)", r, missing, err)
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

}

func TestApplyCICDComputeRejectsNonProductionProfile(t *testing.T) {
	t.Parallel()
	srv := api.NewServer("k")
	getenv := bootEnv(map[string]string{
		pgpools.ReadDSNEnv:    cicdReaderDSN,
		g2PureQueryProfileEnv: "local_lightweight",
	})
	err := applyCICDCompute(srv, getenv, "k", nil, slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("applyCICDCompute(non-production profile) err = %v, want %s refusal", err, g2PureQueryProfileEnv)
	}
}
