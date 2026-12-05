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
	"weak"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/correlationsread"
)

const corrBootTestDSN = "postgres://corruser:corrsecret@corrhost.invalid:5432/corrdb?sslmode=disable"

type corrStubDriver struct{}

func (corrStubDriver) Open(string) (driver.Conn, error) { return corrStubConn{}, nil }

type corrStubConnector struct{}

func (corrStubConnector) Connect(context.Context) (driver.Conn, error) { return corrStubConn{}, nil }
func (corrStubConnector) Driver() driver.Driver                        { return corrStubDriver{} }

type corrStubConn struct{}

func (corrStubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (corrStubConn) Close() error                        { return nil }
func (corrStubConn) Begin() (driver.Tx, error)           { return nil, errors.New("no tx") }

func newCorrStubDB(t *testing.T, maxConns int) *sql.DB {
	t.Helper()
	db := sql.OpenDB(corrStubConnector{})
	db.SetMaxOpenConns(maxConns)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func countClosersNamed(b *boot, name string) int {
	n := 0
	for _, c := range b.closers() {
		if c.name == name {
			n++
		}
	}
	return n
}

func TestCorrelationsWaveWirersRegistered(t *testing.T) {
	t.Parallel()
	for _, lane := range []api.WaveComputeLane{api.WaveLaneKubernetes, api.WaveLaneObservability} {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("waveLaneWirers[%s] is nil, want registered via init()", lane)
		}
	}
}

func TestCorrelationsBootSharesOnePoolAcrossBothFlags(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	srv := api.NewServer(core.URL, "key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	var openCalls, probeCalls, muxCalls atomic.Int32
	stubDB := newCorrStubDB(t, 2)
	local := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"path":"`+r.URL.Path+`"}`)
	})

	env := bootEnv(map[string]string{
		api.KubernetesComputeEnvVar:    "1",
		api.ObservabilityComputeEnvVar: "true",
		correlationsread.DSNEnv:        corrBootTestDSN,
	})
	log, _ := bootLog()
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Log: log}

	// Pre-seed the memoized runtime for b with testable seams to verify
	// exact call counts when applyWaveComputeLanes invokes BOTH wirers.
	rt := correlationsRuntimeFor(deps)
	rt.open = func(cfg correlationsread.Config, _ correlationsread.OpenOptions) (*sql.DB, error) {
		openCalls.Add(1)
		if cfg.MaxConns() != correlationsread.DefaultMaxConns {
			t.Errorf("MaxConns = %d, want %d", cfg.MaxConns(), correlationsread.DefaultMaxConns)
		}
		return stubDB, nil
	}
	rt.probe = func(context.Context, *sql.DB) (correlationsread.Report, error) {
		probeCalls.Add(1)
		return correlationsread.Report{Verdict: correlationsread.VerdictCompatible}, nil
	}
	rt.buildMux = func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
		muxCalls.Add(1)
		return local, nil
	}

	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneKubernetes:    wireCorrelationsWaveLane,
		api.WaveLaneObservability: wireCorrelationsWaveLane,
	}
	if err := applyWaveComputeLanes(srv, wirers, deps); err != nil {
		t.Fatalf("applyWaveComputeLanes: %v", err)
	}
	if openCalls.Load() != 1 || probeCalls.Load() != 1 || muxCalls.Load() != 1 {
		t.Fatalf("calls open=%d probe=%d mux=%d, want 1/1/1 (shared pool and mux)", openCalls.Load(), probeCalls.Load(), muxCalls.Load())
	}
	if got := countClosersNamed(b, correlationsReadPoolCloser); got != 1 {
		t.Fatalf("correlations_read_pool closers = %d, want 1", got)
	}

	h := srv.Handler(api.DefaultV0Sunset)
	for _, path := range []string{"/api/v0/kubernetes/correlations", "/api/v0/observability/coverage/correlations"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(http.MethodGet, path, "", "Bearer key"))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), path) {
			t.Fatalf("%s = %d %q, want 200 local", path, rec.Code, rec.Body.String())
		}
	}
}

func TestCorrelationsBootIndependentFlipAndRollback(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		k8sOn     string
		obsOn     string
		localPath string
		relayPath string
	}{
		{"k8s_only", "1", "0", "/api/v0/kubernetes/correlations", "/api/v0/observability/coverage/correlations"},
		{"obs_only", "0", "1", "/api/v0/observability/coverage/correlations", "/api/v0/kubernetes/correlations"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var coreHits atomic.Int64
			core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				coreHits.Add(1)
				w.WriteHeader(http.StatusAccepted)
			}))
			defer core.Close()

			srv := api.NewServer(core.URL, "key")
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			env := bootEnv(map[string]string{
				api.KubernetesComputeEnvVar:    tc.k8sOn,
				api.ObservabilityComputeEnvVar: tc.obsOn,
				correlationsread.DSNEnv:        corrBootTestDSN,
			})
			deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key"}
			rt := correlationsRuntimeFor(deps)
			rt.open = func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error) {
				return newCorrStubDB(t, 2), nil
			}
			rt.probe = func(context.Context, *sql.DB) (correlationsread.Report, error) {
				return correlationsread.Report{Verdict: correlationsread.VerdictCompatible}, nil
			}
			rt.buildMux = func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
				return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, `{"local":true}`)
				}), nil
			}

			wirers := map[api.WaveComputeLane]waveLaneWirer{
				api.WaveLaneKubernetes:    wireCorrelationsWaveLane,
				api.WaveLaneObservability: wireCorrelationsWaveLane,
			}
			if err := applyWaveComputeLanes(srv, wirers, deps); err != nil {
				t.Fatalf("applyWaveComputeLanes: %v", err)
			}
			h := srv.Handler(api.DefaultV0Sunset)

			recLocal := httptest.NewRecorder()
			h.ServeHTTP(recLocal, waveBootReq(http.MethodGet, tc.localPath, "", "Bearer key"))
			if recLocal.Code != http.StatusOK || coreHits.Load() != 0 {
				t.Fatalf("local %s = %d coreHits=%d, want 200 and 0 core hits", tc.localPath, recLocal.Code, coreHits.Load())
			}
			recRelay := httptest.NewRecorder()
			h.ServeHTTP(recRelay, waveBootReq(http.MethodGet, tc.relayPath, "", "Bearer key"))
			if recRelay.Code != http.StatusAccepted || coreHits.Load() != 1 {
				t.Fatalf("relay %s = %d coreHits=%d, want 202 and 1 core hit", tc.relayPath, recRelay.Code, coreHits.Load())
			}
		})
	}

	t.Run("both_off", func(t *testing.T) {
		t.Parallel()
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusAccepted)
		}))
		defer core.Close()

		srv := api.NewServer(core.URL, "key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

		env := bootEnv(map[string]string{
			api.KubernetesComputeEnvVar:    "0",
			api.ObservabilityComputeEnvVar: "0",
			correlationsread.DSNEnv:        corrBootTestDSN,
			correlationsread.MaxConnsEnv:   "bogus",
		})
		deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key"}
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneKubernetes:    wireCorrelationsWaveLane,
			api.WaveLaneObservability: wireCorrelationsWaveLane,
		}
		if err := applyWaveComputeLanes(srv, wirers, deps); err != nil {
			t.Fatalf("applyWaveComputeLanes with both_off = %v, want nil", err)
		}
		if got := len(b.closers()); got != 0 {
			t.Fatalf("both_off opened %d closers, want 0", got)
		}
		if correlationsBootCacheContains(weak.Make(b)) {
			t.Fatal("both_off created a correlationsBootCache entry, want 0")
		}

		h := srv.Handler(api.DefaultV0Sunset)
		for _, path := range []string{"/api/v0/kubernetes/correlations", "/api/v0/observability/coverage/correlations"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveBootReq(http.MethodGet, path, "", "Bearer key"))
			if rec.Code != http.StatusAccepted {
				t.Fatalf("both_off %s = %d, want 202 relay", path, rec.Code)
			}
		}
		if coreHits.Load() != 2 {
			t.Fatalf("both_off coreHits = %d, want 2", coreHits.Load())
		}
	})
}

func TestCorrelationsBootFailClosed503Cases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		apiKey      string
		env         map[string]string
		probe       func(context.Context, *sql.DB) (correlationsread.Report, error)
		wantMissing string
	}{
		{
			name:        "missing_shared_key",
			apiKey:      "",
			env:         map[string]string{correlationsread.DSNEnv: corrBootTestDSN},
			wantMissing: "enforcement source (shared key)",
		},
		{
			name:        "missing_dsn",
			apiKey:      "key",
			env:         map[string]string{},
			wantMissing: correlationsread.DSNEnv,
		},
		{
			name:   "probe_error",
			apiKey: "key",
			env:    map[string]string{correlationsread.DSNEnv: corrBootTestDSN},
			probe: func(context.Context, *sql.DB) (correlationsread.Report, error) {
				return correlationsread.Report{}, context.DeadlineExceeded
			},
			wantMissing: "failed (reason=timeout)",
		},
		{
			name:   "probe_incompatible",
			apiKey: "key",
			env:    map[string]string{correlationsread.DSNEnv: corrBootTestDSN},
			probe: func(context.Context, *sql.DB) (correlationsread.Report, error) {
				return correlationsread.Report{Verdict: correlationsread.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil
			},
			wantMissing: "incompatible (missing: fact_records.payload)",
		},
		{
			name:   "probe_absent",
			apiKey: "key",
			env:    map[string]string{correlationsread.DSNEnv: corrBootTestDSN},
			probe: func(context.Context, *sql.DB) (correlationsread.Report, error) {
				return correlationsread.Report{Verdict: correlationsread.VerdictAbsent, Missing: []string{"table fact_records"}}, nil
			},
			wantMissing: "absent (missing: table fact_records)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()

			srv := api.NewServer(core.URL, tc.apiKey)
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			vars := map[string]string{api.KubernetesComputeEnvVar: "1"}
			for k, v := range tc.env {
				vars[k] = v
			}
			deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: tc.apiKey}
			rt := correlationsRuntimeFor(deps)
			rt.open = func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error) {
				return newCorrStubDB(t, 2), nil
			}
			if tc.probe != nil {
				rt.probe = tc.probe
			}
			h, missing, err := wireCorrelationsWaveLane(deps)
			if err != nil || h != nil || len(missing) == 0 || !strings.Contains(strings.Join(missing, ","), tc.wantMissing) {
				t.Fatalf("wire = (%v, %v, %v), want nil handler and missing containing %q", h, missing, err, tc.wantMissing)
			}
			if strings.Contains(strings.Join(missing, ","), "corrsecret") {
				t.Fatalf("missing leaks secret: %v", missing)
			}
		})
	}
}

func TestCorrelationsBootRefusalsAndTelemetryReuse(t *testing.T) {
	t.Parallel()

	t.Run("invalid_config_refuses", func(t *testing.T) {
		t.Parallel()
		_, _, err := wireCorrelationsWaveLane(waveLaneBootDeps{
			Getenv: bootEnv(map[string]string{correlationsread.MaxConnsEnv: "4"}),
			APIKey: "key",
		})
		if err == nil || !strings.Contains(err.Error(), correlationsread.MaxConnsEnv) {
			t.Fatalf("err = %v, want config refusal", err)
		}
	})

	t.Run("primary_line_overflow_refuses", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			adminMutation: &adminMutationRuntime{perReplicaConns: 123},
			contentReader: &contentReaderRuntime{db: newCorrStubDB(t, 2)},
		}
		deps := waveLaneBootDeps{
			Boot:   b,
			Getenv: bootEnv(map[string]string{correlationsread.DSNEnv: corrBootTestDSN}),
			APIKey: "key",
		}
		_, _, err := wireCorrelationsWaveLane(deps)
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("err = %v, want primary-line pool budget refusal", err)
		}
	})

	t.Run("open_telemetry_and_mux_errors_refuse", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			edit func(*correlationsLaneRuntime)
			want string
		}{
			{"telemetry", func(rt *correlationsLaneRuntime) {
				rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
					return nil, errors.New("otel boom")
				}
			}, "otel providers"},
			{"open", func(rt *correlationsLaneRuntime) {
				rt.open = func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error) {
					return nil, errors.New("open boom")
				}
			}, "open boom"},
			{"mux", func(rt *correlationsLaneRuntime) {
				rt.open = func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error) {
					return newCorrStubDB(t, 2), nil
				}
				rt.probe = func(context.Context, *sql.DB) (correlationsread.Report, error) {
					return correlationsread.Report{Verdict: correlationsread.VerdictCompatible}, nil
				}
				rt.buildMux = func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
					return nil, errors.New("mux boom")
				}
			}, "mux boom"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				rt := newCorrelationsLaneRuntime(waveLaneBootDeps{
					Boot:   b,
					Getenv: bootEnv(map[string]string{correlationsread.DSNEnv: corrBootTestDSN}),
					APIKey: "key",
				})
				tc.edit(rt)
				_, _, err := rt.resolve(b)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err = %v, want containing %q", err, tc.want)
				}
			})
		}
	})

	t.Run("reuses_earlier_telemetry_and_builds_real_mux", func(t *testing.T) {
		t.Parallel()
		tel, err := telemetryBuilder(bootEnv(nil), nil)
		if err != nil {
			t.Fatalf("telemetryBuilder: %v", err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })

		// Exercise bootTelemetryFromAuth, bootTelemetryFromAdmin, bootTelemetryFromReaders,
		// and contentReaderPerReplicaConns branches.
		if contentReaderPerReplicaConns(nil) != 0 || contentReaderPerReplicaConns(&boot{}) != 0 {
			t.Fatal("contentReaderPerReplicaConns must be 0 when unset")
		}
		if got := bootTelemetryFromAuth(&boot{libraryAuth: &libraryAuth{telemetry: tel}}); got != tel {
			t.Fatal("bootTelemetryFromAuth did not return auth telemetry")
		}
		if got := bootTelemetryFromAdmin(&boot{adminMutation: &adminMutationRuntime{tel: tel}}); got != tel {
			t.Fatal("bootTelemetryFromAdmin did not return admin telemetry")
		}
		for _, cand := range []*boot{
			{collectorFailureReader: &collectorFailureReaderRuntime{tel: tel}},
			{supplyChainReader: &supplyChainReaderRuntime{tel: tel}},
			{supplyChainSuppressionWriter: &supplyChainSuppressionWriterRuntime{tel: tel}},
			{codeFlowReader: &codeFlowReaderRuntime{tel: tel}},
			{codeStores: &codeStoresRuntime{tel: tel}},
			{statusReader: &statusReaderRuntime{tel: tel}},
			{impactReader: &impactReaderRuntime{tel: tel}},
			{repositoriesReader: &repositoriesReaderRuntime{tel: tel}},
			{findingsReader: &findingsReaderRuntime{tel: tel}},
			{packageRegistryReader: &packageRegistryReaderRuntime{tel: tel}},
			{contentReader: &contentReaderRuntime{tel: tel}},
		} {
			if got := bootTelemetryFromReaders(cand); got != tel {
				t.Fatalf("bootTelemetryFromReaders(%+v) = %v, want tel", cand, got)
			}
		}

		b := &boot{contentReader: &contentReaderRuntime{tel: tel, db: newCorrStubDB(t, 2)}}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		rt := newCorrelationsLaneRuntime(waveLaneBootDeps{
			Boot:   b,
			Getenv: bootEnv(map[string]string{correlationsread.DSNEnv: corrBootTestDSN, "SECRET_ENV": "never"}),
			APIKey: "key",
		})
		rt.open = func(correlationsread.Config, correlationsread.OpenOptions) (*sql.DB, error) {
			return newCorrStubDB(t, 2), nil
		}
		rt.probe = func(context.Context, *sql.DB) (correlationsread.Report, error) {
			return correlationsread.Report{Verdict: correlationsread.VerdictCompatible}, nil
		}
		h, missing, err := rt.resolve(b)
		if err != nil || len(missing) != 0 || h == nil {
			t.Fatalf("resolve = (%v, %v, %v), want real coreserve mux", h, missing, err)
		}
		if countClosersNamed(b, otelProvidersCloser) != 0 {
			t.Fatal("reused telemetry must not register a second otel closer")
		}
		deps := correlationsMuxDeps(bootEnv(map[string]string{"SECRET_ENV": "never"}), "key", nil, nil, nil)
		if deps.Graph != nil || deps.GovernanceAudit != nil || deps.Profile != correlationsQueryProfile || deps.Getenv("SECRET_ENV") != "" {
			t.Fatalf("correlationsMuxDeps = %+v", deps)
		}
	})
}
