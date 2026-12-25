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

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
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

	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	var muxCalls atomic.Int32
	stubDB := newCorrStubDB(t, 2)
	local := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"path":"`+r.URL.Path+`"}`)
	})

	env := bootEnv(map[string]string{
		pgpools.ReadDSNEnv: corrBootTestDSN,
	})
	log, _ := bootLog()
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Log: log}

	// Pre-seed the memoized runtime for b with testable seams to verify
	// exact call counts when applyWaveComputeLanes invokes BOTH wirers.
	stagedBootPG(b, stagedPGRead(stubDB))
	rt := correlationsRuntimeFor(deps)
	rt.buildMux = func(func(string) string, string, *sql.DB, localquery.GraphQuery, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error) {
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
	if muxCalls.Load() != 1 {
		t.Fatalf("calls mux=%d, want 1 (shared pool and mux)", muxCalls.Load())
	}
	if got := countClosersNamed(b, otelProvidersCloser); got != 1 {
		t.Fatalf("otel_providers closers = %d, want 1", got)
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

func TestCorrelationsBootUnconfiguredStrayMaxConnsOpensNothing(t *testing.T) {
	t.Parallel()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	env := bootEnv(map[string]string{
		pgpools.ReadDSNEnv:      "",
		pgpools.ReadMaxConnsEnv: "bogus",
	})
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key"}
	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneKubernetes:    wireCorrelationsWaveLane,
		api.WaveLaneObservability: wireCorrelationsWaveLane,
	}
	if err := applyWaveComputeLanes(srv, wirers, deps); err != nil {
		t.Fatalf("applyWaveComputeLanes with unset DSN = %v, want nil", err)
	}
	if got := len(b.closers()); got != 0 {
		t.Fatalf("unset DSN opened %d closers, want 0", got)
	}

	h := srv.Handler(api.DefaultV0Sunset)
	for _, path := range []string{"/api/v0/kubernetes/correlations", "/api/v0/observability/coverage/correlations"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(http.MethodGet, path, "", "Bearer key"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unset DSN %s = %d %q, want local unconfigured 503", path, rec.Code, rec.Body.String())
		}
	}
}

func TestCorrelationsBootFailClosed503Cases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		apiKey      string
		env         map[string]string
		probe       func(context.Context, *sql.DB) (pgpools.Report, error)
		wantMissing string
	}{
		{
			name:        "missing_shared_key",
			apiKey:      "",
			env:         map[string]string{pgpools.ReadDSNEnv: corrBootTestDSN},
			wantMissing: "enforcement source (shared key)",
		},
		{
			name:        "missing_dsn",
			apiKey:      "key",
			env:         map[string]string{},
			wantMissing: pgpools.ReadDSNEnv,
		},
		{
			name:   "probe_error",
			apiKey: "key",
			env:    map[string]string{pgpools.ReadDSNEnv: corrBootTestDSN},
			probe: func(context.Context, *sql.DB) (pgpools.Report, error) {
				return pgpools.Report{}, context.DeadlineExceeded
			},
			wantMissing: "failed (reason=timeout)",
		},
		{
			name:   "probe_incompatible",
			apiKey: "key",
			env:    map[string]string{pgpools.ReadDSNEnv: corrBootTestDSN},
			probe: func(context.Context, *sql.DB) (pgpools.Report, error) {
				return pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil
			},
			wantMissing: "incompatible (missing: fact_records.payload)",
		},
		{
			name:   "probe_absent",
			apiKey: "key",
			env:    map[string]string{pgpools.ReadDSNEnv: corrBootTestDSN},
			probe: func(context.Context, *sql.DB) (pgpools.Report, error) {
				return pgpools.Report{Verdict: pgpools.VerdictAbsent, Missing: []string{"table fact_records"}}, nil
			},
			wantMissing: "absent (missing: table fact_records)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := api.NewServer(tc.apiKey)
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			vars := map[string]string{}
			for k, v := range tc.env {
				vars[k] = v
			}
			deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: tc.apiKey}
			rt := correlationsRuntimeFor(deps)
			_ = rt
			if tc.probe != nil {
				stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: " + tc.wantMissing}))
			} else if vars[pgpools.ReadDSNEnv] != "" {
				stagedBootPG(b, stagedPGRead(newCorrStubDB(t, 2)))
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
			{"mux", func(rt *correlationsLaneRuntime) {
				rt.buildMux = func(func(string) string, string, *sql.DB, localquery.GraphQuery, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error) {
					return nil, errors.New("mux boom")
				}
			}, "mux boom"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				stagedBootPG(b, stagedPGRead(newCorrStubDB(t, 2)))
				rt := newCorrelationsLaneRuntime(waveLaneBootDeps{
					Boot:   b,
					Getenv: bootEnv(map[string]string{pgpools.ReadDSNEnv: corrBootTestDSN}),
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

		b := &boot{contentReader: &contentReaderRuntime{tel: tel, db: newCorrStubDB(t, 2)}}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		rt := newCorrelationsLaneRuntime(waveLaneBootDeps{
			Boot:   b,
			Getenv: bootEnv(map[string]string{pgpools.ReadDSNEnv: corrBootTestDSN, "SECRET_ENV": "never"}),
			APIKey: "key",
		})
		stagedBootPG(b, stagedPGRead(newCorrStubDB(t, 2)))
		h, missing, err := rt.resolve(b)
		if err != nil || len(missing) != 0 || h == nil {
			t.Fatalf("resolve = (%v, %v, %v), want real coreserve mux", h, missing, err)
		}
		if countClosersNamed(b, otelProvidersCloser) != 0 {
			t.Fatal("reused telemetry must not register a second otel closer")
		}
		deps := correlationsMuxDeps(bootEnv(map[string]string{"SECRET_ENV": "never"}), "key", nil, nil, nil, nil)
		if deps.Graph != nil || deps.GovernanceAudit != nil || deps.Profile != correlationsQueryProfile || deps.Getenv("SECRET_ENV") != "" {
			t.Fatalf("correlationsMuxDeps = %+v", deps)
		}
	})
}
