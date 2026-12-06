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
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/replatformingread"
)

func testReplatformingTelemetry(t *testing.T) *telemetry {
	t.Helper()
	p, err := otelsdk.New(context.Background(), otelsdk.Config{
		Getenv: func(string) string { return "" },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("otelsdk.New() = %v", err)
	}
	tel, err := telemetryFrom(p, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		_ = p.Shutdown(context.Background())
		t.Fatalf("telemetryFrom() = %v", err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return tel
}

func TestReplatformingRequestBudgetUnderServerWriteTimeout(t *testing.T) {
	if api.ReplatformingRequestBudget <= 0 || api.ReplatformingRequestBudget >= serverWriteTimeout {
		t.Fatalf("ReplatformingRequestBudget = %s, want in (0, %s)",
			api.ReplatformingRequestBudget, serverWriteTimeout)
	}
}

func TestApplyReplatformingComputeOffReadsOnlyFlag(t *testing.T) {
	var readKeys []string
	getenv := func(key string) string {
		readKeys = append(readKeys, key)
		return ""
	}
	sourceCalled := false
	srv := api.NewServer("https://core:8443", "secret")
	err := applyReplatformingCompute(srv, getenv, "secret", func() (*replatformingReader, []string, error) {
		sourceCalled = true
		return nil, nil, errors.New("must not run when flag is off")
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyReplatformingCompute(off) = %v", err)
	}
	if sourceCalled {
		t.Fatal("reader source ran when replatforming flag was off")
	}
	if len(readKeys) != 1 || readKeys[0] != api.ReplatformingComputeEnvVar {
		t.Fatalf("flag OFF read keys %v, want only [%s]", readKeys, api.ReplatformingComputeEnvVar)
	}
}

func TestApplyReplatformingComputeRejectsNonProductionProfile(t *testing.T) {
	srv := api.NewServer("https://core:8443", "secret")
	getenv := bootEnv(map[string]string{
		api.ReplatformingComputeEnvVar: "1",
		g2PureQueryProfileEnv:          "local_lightweight",
	})
	err := applyReplatformingCompute(srv, getenv, "secret", nil, nil)
	if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), "production") {
		t.Fatalf("applyReplatformingCompute(bad profile) = %v, want error naming %s and production", err, g2PureQueryProfileEnv)
	}
}

func TestApplyReplatformingComputeNoAPIKeyStaysUnmounted(t *testing.T) {
	log, buf := bootLog()
	sourceCalled := false
	srv := api.NewServer("https://core:8443", "")
	getenv := bootEnv(map[string]string{api.ReplatformingComputeEnvVar: "true"})
	err := applyReplatformingCompute(srv, getenv, "", func() (*replatformingReader, []string, error) {
		sourceCalled = true
		return nil, nil, nil
	}, log)
	if err != nil {
		t.Fatalf("applyReplatformingCompute(no key) = %v", err)
	}
	if sourceCalled {
		t.Fatal("reader source called with empty apiKey")
	}
	if !strings.Contains(buf.String(), "enforcement source (shared key)") {
		t.Fatalf("logs = %q, want missing enforcement source", buf.String())
	}
}

func TestApplyReplatformingComputeMissingReaderAndErrors(t *testing.T) {
	core := newCountingTestCore(t)
	defer core.srv.Close()

	for _, tc := range []struct {
		name   string
		source replatformingReaderSource
		want   string
	}{
		{
			name:   "nil source",
			source: nil,
			want:   replatformingread.DSNEnv,
		},
		{
			name: "missing probe table",
			source: func() (*replatformingReader, []string, error) {
				return nil, []string{"schema probe for the replatforming reader role: absent (missing: table fact_records)"}, nil
			},
			want: "table fact_records",
		},
		{
			name: "nil reader without missing slice",
			source: func() (*replatformingReader, []string, error) {
				return &replatformingReader{DB: nil}, nil, nil
			},
			want: "unconfigured",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log, buf := bootLog()
			srv := api.NewServer(core.srv.URL, "secret")
			getenv := bootEnv(map[string]string{api.ReplatformingComputeEnvVar: "1"})
			if err := applyReplatformingCompute(srv, getenv, "secret", tc.source, log); err != nil {
				t.Fatalf("applyReplatformingCompute() = %v", err)
			}
			if !strings.Contains(buf.String(), tc.want) {
				t.Fatalf("logs = %q, want %q", buf.String(), tc.want)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors", nil)
			req.Header.Set("Authorization", "Bearer secret")
			rec := httptest.NewRecorder()
			srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("GET selectors = %d, want 503", rec.Code)
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Fatalf("Retry-After = %q, want empty on unconfigured 503", rec.Header().Get("Retry-After"))
			}
		})
	}
	if core.hits.Load() != 0 {
		t.Fatalf("core hits = %d, want 0", core.hits.Load())
	}

	t.Run("source error aborts boot", func(t *testing.T) {
		srv := api.NewServer(core.srv.URL, "secret")
		getenv := bootEnv(map[string]string{api.ReplatformingComputeEnvVar: "1"})
		wantErr := errors.New("boom")
		err := applyReplatformingCompute(srv, getenv, "secret", func() (*replatformingReader, []string, error) {
			return nil, nil, wantErr
		}, nil)
		if !errors.Is(err, wantErr) || !strings.Contains(err.Error(), api.ReplatformingComputeEnvVar) {
			t.Fatalf("error = %v, want wrapped %v naming %s", err, wantErr, api.ReplatformingComputeEnvVar)
		}
	})
}

func TestBuildReplatformingMuxRequiresDBAndShieldsEnv(t *testing.T) {
	if _, err := buildReplatformingMuxForFlag(nil, "secret", nil, nil, nil, api.ReplatformingComputeEnvVar); err == nil {
		t.Fatal("buildReplatformingMuxForFlag(nil DB) = nil, want error")
	}
	if v := replatformingGateGetenv()(replatformingread.DSNEnv); v != "" {
		t.Fatalf("replatformingGateGetenv(%s) = %q, want empty", replatformingread.DSNEnv, v)
	}
	core := newCountingTestCore(t)
	defer core.srv.Close()
	db := statusFakePool(t, 2)
	tel := testReplatformingTelemetry(t)
	srv := api.NewServer(core.srv.URL, "secret")
	getenv := bootEnv(map[string]string{
		api.ReplatformingComputeEnvVar: "1",
		g2PureQueryProfileEnv:          "production",
		"ESHU_GRAPH_READ_URI":          "bolt://127.0.0.1:1",
		"ESHU_NEO4J_URI":               "bolt://127.0.0.1:1",
	})
	log, _ := bootLog()
	err := applyReplatformingCompute(srv, getenv, "secret", func() (*replatformingReader, []string, error) {
		return &replatformingReader{DB: db, Instruments: tel.instruments}, nil, nil
	}, log)
	if err != nil {
		t.Fatalf("applyReplatformingCompute(PG-only + bogus neo4j env) = %v", err)
	}
}

func TestReplatformingReaderRuntimeBuildMemoizeAndCloser(t *testing.T) {
	cfg, err := replatformingread.LoadConfig(bootEnv(map[string]string{
		replatformingread.DSNEnv: "postgres://reader:pw@127.0.0.1:5432/eshu",
	}))
	if err != nil {
		t.Fatalf("LoadConfig() = %v", err)
	}
	tel := testReplatformingTelemetry(t)
	b := &boot{}
	apiSrv := api.NewServer("https://core:8443", "secret")
	rt := newReplatformingReaderRuntime(b, apiSrv, bootEnv(nil), nil)

	calls := 0
	db := statusFakePool(t, 2)
	rt.loadConfig = func(func(string) string) (replatformingread.Config, error) {
		calls++
		return cfg, nil
	}
	rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		return tel, nil
	}
	rt.open = func(replatformingread.Config, replatformingread.OpenOptions) (*sql.DB, error) {
		return db, nil
	}
	rt.probe = func(context.Context, *sql.DB) (replatformingread.Report, error) {
		return replatformingread.Report{Verdict: replatformingread.VerdictCompatible}, nil
	}

	r1, missing1, err1 := rt.source()
	r2, missing2, err2 := rt.source()
	if err1 != nil || err2 != nil || len(missing1) != 0 || len(missing2) != 0 {
		t.Fatalf("source() = (%v, %v), (%v, %v), want nil missing/error", missing1, err1, missing2, err2)
	}
	if r1 != r2 || r1 == nil || r1.DB != db || calls != 1 {
		t.Fatalf("source() memoization failed: calls=%d r1=%p r2=%p", calls, r1, r2)
	}
	if b.wave5Telemetry != tel {
		t.Fatal("wave5Telemetry not cached on boot")
	}
	if len(b.wave5PrimaryPools) != 1 || b.wave5PrimaryPools[0].name != replatformingProbeRole || b.wave5PrimaryPools[0].conns != 2 {
		t.Fatalf("wave5PrimaryPools = %+v, want [%s=2]", b.wave5PrimaryPools, replatformingProbeRole)
	}
	closers := b.closers()
	if len(closers) != 2 || closers[0].name != replatformingReadPoolCloser || closers[1].name != otelProvidersCloser {
		t.Fatalf("closers = %+v, want [%s, %s]", closers, replatformingReadPoolCloser, otelProvidersCloser)
	}
}

func TestReplatformingReaderRuntimeAbsentDSNAndProbeVerdicts(t *testing.T) {
	t.Run("absent DSN", func(t *testing.T) {
		rt := newReplatformingReaderRuntime(&boot{}, nil, bootEnv(nil), nil)
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			t.Fatal("telemetryBuilder must not run when DSN is absent")
			return nil, nil
		}
		reader, missing, err := rt.source()
		if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], replatformingread.DSNEnv) {
			t.Fatalf("source(absent) = (%v, %v, %v)", reader, missing, err)
		}
	})

	t.Run("invalid config", func(t *testing.T) {
		rt := newReplatformingReaderRuntime(&boot{}, nil, bootEnv(map[string]string{
			replatformingread.MaxConnsEnv: "4",
		}), nil)
		if _, _, err := rt.source(); err == nil || !strings.Contains(err.Error(), replatformingread.DSNEnv) {
			t.Fatalf("source(bad cfg) = %v, want %s error", err, replatformingread.DSNEnv)
		}
	})

	for _, tc := range []struct {
		name   string
		report replatformingread.Report
		err    error
		want   string
	}{
		{
			name: "probe error",
			err:  errors.New("dial tcp 127.0.0.1:1: connect: connection refused"),
			want: "failed (reason=",
		},
		{
			name:   "absent relation",
			report: replatformingread.Report{Verdict: replatformingread.VerdictAbsent, Missing: []string{"table fact_records"}},
			want:   "absent (missing: table fact_records)",
		},
		{
			name:   "incompatible column",
			report: replatformingread.Report{Verdict: replatformingread.VerdictIncompatible, Missing: []string{"fact_records.payload"}},
			want:   "incompatible (missing: fact_records.payload)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := replatformingread.LoadConfig(bootEnv(map[string]string{
				replatformingread.DSNEnv: "postgres://reader:pw@127.0.0.1:5432/eshu",
			}))
			if err != nil {
				t.Fatalf("LoadConfig() = %v", err)
			}
			tel := testReplatformingTelemetry(t)
			b := &boot{}
			rt := newReplatformingReaderRuntime(b, nil, bootEnv(nil), nil)
			rt.loadConfig = func(func(string) string) (replatformingread.Config, error) { return cfg, nil }
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return tel, nil }
			rt.open = func(replatformingread.Config, replatformingread.OpenOptions) (*sql.DB, error) {
				return statusFakePool(t, 2), nil
			}
			rt.probe = func(context.Context, *sql.DB) (replatformingread.Report, error) {
				return tc.report, tc.err
			}
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source() = (%v, %v, %v), want %q", reader, missing, err, tc.want)
			}
			if len(b.closers()) != 2 || b.closers()[0].name != replatformingReadPoolCloser {
				t.Fatalf("pool closer not registered on probe miss: %+v", b.closers())
			}
		})
	}
}

func TestReplatformingReaderPrimaryLineBudgetAndWave5TelemetryReuse(t *testing.T) {
	share := poolbudget.PrimaryPerReplicaShare()
	servicesDB := statusFakePool(t, share-2)
	servicesTel := testReplatformingTelemetry(t)
	b := &boot{
		servicesReader: &servicesReaderRuntime{db: servicesDB, tel: servicesTel},
	}

	t.Run("exact share passes and reuses services telemetry", func(t *testing.T) {
		cfg, err := replatformingread.LoadConfig(bootEnv(map[string]string{
			replatformingread.DSNEnv: "postgres://reader:pw@127.0.0.1:5432/eshu",
		}))
		if err != nil {
			t.Fatalf("LoadConfig() = %v", err)
		}
		rt := newReplatformingReaderRuntime(b, nil, bootEnv(nil), nil)
		rt.loadConfig = func(func(string) string) (replatformingread.Config, error) { return cfg, nil }
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			t.Fatal("must reuse servicesReader.tel instead of building a second provider")
			return nil, nil
		}
		rt.open = func(replatformingread.Config, replatformingread.OpenOptions) (*sql.DB, error) {
			return statusFakePool(t, 2), nil
		}
		rt.probe = func(context.Context, *sql.DB) (replatformingread.Report, error) {
			return replatformingread.Report{Verdict: replatformingread.VerdictCompatible}, nil
		}
		if _, missing, err := rt.source(); err != nil || len(missing) != 0 {
			t.Fatalf("source(at boundary) = (%v, %v)", missing, err)
		}
		if len(b.closers()) != 1 || b.closers()[0].name != replatformingReadPoolCloser {
			t.Fatalf("closers = %+v, want only %s when telemetry reused", b.closers(), replatformingReadPoolCloser)
		}
	})

	t.Run("share plus one refuses", func(t *testing.T) {
		b2 := &boot{
			servicesReader: &servicesReaderRuntime{db: statusFakePool(t, share-1), tel: servicesTel},
		}
		cfg, err := replatformingread.LoadConfig(bootEnv(map[string]string{
			replatformingread.DSNEnv: "postgres://reader:pw@127.0.0.1:5432/eshu",
		}))
		if err != nil {
			t.Fatalf("LoadConfig() = %v", err)
		}
		rt := newReplatformingReaderRuntime(b2, nil, bootEnv(nil), nil)
		rt.loadConfig = func(func(string) string) (replatformingread.Config, error) { return cfg, nil }
		_, _, err = rt.source()
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") || !strings.Contains(err.Error(), replatformingProbeRole) {
			t.Fatalf("source(overflow) = %v, want primary-line pool budget refusal", err)
		}
	})
}

func TestReplatformingReaderRuntimeOpenTelemetryErrorsAndWave5(t *testing.T) {
	cfg, err := replatformingread.LoadConfig(bootEnv(map[string]string{
		replatformingread.DSNEnv: "postgres://reader:pw@127.0.0.1:5432/eshu",
	}))
	if err != nil {
		t.Fatalf("LoadConfig() = %v", err)
	}
	wantErr := errors.New("boom")

	t.Run("telemetry error", func(t *testing.T) {
		rt := newReplatformingReaderRuntime(&boot{}, nil, bootEnv(nil), nil)
		rt.loadConfig = func(func(string) string) (replatformingread.Config, error) { return cfg, nil }
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, wantErr }
		if _, _, err := rt.source(); !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
	})

	t.Run("open error", func(t *testing.T) {
		tel := testReplatformingTelemetry(t)
		rt := newReplatformingReaderRuntime(&boot{}, nil, bootEnv(nil), nil)
		rt.loadConfig = func(func(string) string) (replatformingread.Config, error) { return cfg, nil }
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return tel, nil }
		rt.open = func(replatformingread.Config, replatformingread.OpenOptions) (*sql.DB, error) { return nil, wantErr }
		if _, _, err := rt.source(); !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
	})

	t.Run("duplicate RegisterConnectFailures and RegisterDBStats errors", func(t *testing.T) {
		tel := testReplatformingTelemetry(t)
		if _, err := tel.providers.RegisterConnectFailures(replatformingread.PoolName, replatformingread.ConnectReasons()); err != nil {
			t.Fatalf("pre-register connect failures: %v", err)
		}
		rt := newReplatformingReaderRuntime(&boot{wave5Telemetry: tel}, nil, bootEnv(nil), nil)
		rt.loadConfig = func(func(string) string) (replatformingread.Config, error) { return cfg, nil }
		if _, _, err := rt.source(); err == nil {
			t.Fatal("duplicate RegisterConnectFailures succeeded, want error")
		}

		tel2 := testReplatformingTelemetry(t)
		rt2 := newReplatformingReaderRuntime(&boot{wave5Telemetry: tel2}, nil, bootEnv(nil), nil)
		rt2.loadConfig = func(func(string) string) (replatformingread.Config, error) { return cfg, nil }
		rt2.open = func(replatformingread.Config, replatformingread.OpenOptions) (*sql.DB, error) { return nil, nil }
		if _, _, err := rt2.source(); err == nil {
			t.Fatal("RegisterDBStats(nil) succeeded, want error")
		}
	})

	t.Run("applyWave5Lanes wires nil and boot", func(t *testing.T) {
		srv := newServer("https://core:8443", "secret", slog.New(slog.NewTextHandler(io.Discard, nil)))
		apiSrv := api.NewServer("https://core:8443", "secret")
		t.Setenv(api.ReplatformingComputeEnvVar, "1")
		t.Setenv(replatformingread.DSNEnv, "")
		if err := srv.applyWave5Lanes(nil, apiSrv, nil); err != nil {
			t.Fatalf("applyWave5Lanes(nil boot) = %v", err)
		}
		b := &boot{api: apiSrv}
		if err := srv.applyWave5Lanes(b, apiSrv, nil); err != nil {
			t.Fatalf("applyWave5Lanes(boot) = %v", err)
		}
		if b.replatformingReader == nil {
			t.Fatal("b.replatformingReader == nil")
		}
	})
}

type countingTestCore struct {
	srv  *httptest.Server
	hits interface{ Load() int64 }
}

func newCountingTestCore(t *testing.T) countingTestCore {
	t.Helper()
	srv, hits := countingCore(t)
	return countingTestCore{srv: srv, hits: hits}
}
