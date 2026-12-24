// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

const manifestTestDSN = "postgres://muser:mpass@mhost.invalid:5432/mdb?sslmode=disable"

func TestManifestBootUnconfiguredOpensNoPool(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{
		pgpools.ReadDSNEnv:      "",
		pgpools.ReadMaxConnsEnv: "not-an-int",
	}}
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneManifest: wireManifestCompute,
	}, waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key",
	}); err != nil {
		t.Fatalf("unconfigured boot err = %v", err)
	}
	if len(b.closers()) != 0 {
		t.Fatalf("unconfigured boot opened %d pools, want 0", len(b.closers()))
	}
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1", "", "Bearer key"))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("unconfigured status = %d %q, want local unconfigured 503", rec.Code, rec.Body.String())
	}
}

func TestManifestBootWireBranches(t *testing.T) {
	t.Parallel()

	t.Run("invalid query profile refuses boot", func(t *testing.T) {
		t.Parallel()
		_, _, err := wireManifestComputeWith(waveLaneBootDeps{
			Getenv: bootEnv(map[string]string{
				pgpools.ReadDSNEnv: manifestTestDSN,
				manifestQueryEnv:   "minimal",
			}),
			APIKey: "key",
		}, defaultManifestWireSeams())
		if err == nil || !strings.Contains(err.Error(), "minimal") {
			t.Fatalf("err = %v, want query profile refusal", err)
		}
	})

	t.Run("empty api key returns missing without reading DSN", func(t *testing.T) {
		t.Parallel()
		env := &recordingEnv{vars: map[string]string{pgpools.ReadDSNEnv: manifestTestDSN}}
		h, missing, err := wireManifestComputeWith(waveLaneBootDeps{Getenv: env.get}, defaultManifestWireSeams())
		if err != nil || h != nil || len(missing) != 1 || !strings.Contains(missing[0], "shared key") {
			t.Fatalf("got (%v, %v, %v), want missing shared key", h, missing, err)
		}
		for _, k := range env.read {
			if k == pgpools.ReadDSNEnv {
				t.Fatalf("empty key read %s", k)
			}
		}
	})
	t.Run("unset DSN fails closed 503 with zero core calls", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("key")
		b := &boot{api: srv}
		if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneManifest: wireManifestCompute,
		}, waveLaneBootDeps{
			Boot: b, Server: srv, APIKey: "key",
			Getenv: bootEnv(nil),
		}); err != nil {
			t.Fatalf("apply err = %v", err)
		}
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1", "", "Bearer key"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unset DSN = %d %q, want local 503", rec.Code, rec.Body.String())
		}
	})
	t.Run("incompatible, absent, and failed probe return missing and fail closed 503", func(t *testing.T) {
		t.Parallel()
		for name := range map[string]func(context.Context, *sql.DB) (pgpools.Report, error){
			"incompatible": func(context.Context, *sql.DB) (pgpools.Report, error) {
				return pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil
			},
			"absent": func(context.Context, *sql.DB) (pgpools.Report, error) {
				return pgpools.Report{Verdict: pgpools.VerdictAbsent, Missing: []string{"table fact_records"}}, nil
			},
			"failed": func(context.Context, *sql.DB) (pgpools.Report, error) {
				return pgpools.Report{}, context.DeadlineExceeded
			},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				log, buf := bootLog()
				srv := api.NewServer("key")
				b := &boot{api: srv}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				seams := defaultManifestWireSeams()
				miss := "schema probe for the read role: " + name
				if name == "failed" {
					miss = "schema probe for the read role: failed (reason=timeout)"
				}
				stagedBootPG(b, stagedPGReadUnready(t, []string{miss}))
				seams.buildMux = func(func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error) {
					t.Error("buildMux must not be called when probe fails")
					return nil, nil
				}
				wirers := map[api.WaveComputeLane]waveLaneWirer{
					api.WaveLaneManifest: func(d waveLaneBootDeps) (http.Handler, []string, error) {
						return wireManifestComputeWith(d, seams)
					},
				}
				err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
					Boot: b, Server: srv, APIKey: "key", Log: log,
					Getenv: bootEnv(map[string]string{
						pgpools.ReadDSNEnv: manifestTestDSN,
					}),
				})
				if err != nil {
					t.Fatalf("apply err = %v", err)
				}
				if !strings.Contains(buf.String(), `"level":"ERROR"`) {
					t.Errorf("logs = %s, want ERROR for probe %s", buf.String(), name)
				}
				rec := httptest.NewRecorder()
				srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1", "", "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("%s status = %d, want fail-closed 503", name, rec.Code)
				}
			})
		}
	})

	t.Run("compatible probe builds real coreserve mux and serves locally", func(t *testing.T) {
		t.Parallel()
		log, _ := bootLog()
		srv := api.NewServer("key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
		seams := defaultManifestWireSeams()
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneManifest: func(d waveLaneBootDeps) (http.Handler, []string, error) {
				return wireManifestComputeWith(d, seams)
			},
		}
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot: b, Server: srv, APIKey: "key", Log: log,
			Getenv: bootEnv(map[string]string{
				pgpools.ReadDSNEnv: manifestTestDSN,
			}),
		})
		if err != nil {
			t.Fatalf("apply err = %v", err)
		}
		// Missing repository_id hits core's real manifest.Handler and answers 400 with zero DB or core calls!
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies", "", "Bearer key"))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "repository_id is required") {
			t.Fatalf("wired local 400 = %d %q, want 400 repository_id is required", rec.Code, rec.Body.String())
		}
	})

	t.Run("telemetry, open, and mux errors refuse boot", func(t *testing.T) {
		t.Parallel()
		baseEnv := bootEnv(map[string]string{pgpools.ReadDSNEnv: manifestTestDSN})
		for name, tweak := range map[string]func(*waveLaneBootDeps, *manifestWireSeams){
			"telemetry": func(d *waveLaneBootDeps, _ *manifestWireSeams) {
				d.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
					return nil, errors.New("otel broken")
				}
			},
			"mux": func(_ *waveLaneBootDeps, s *manifestWireSeams) {
				s.buildMux = func(func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error) {
					return nil, errors.New("mux broken")
				}
			},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
				d := waveLaneBootDeps{Boot: b, Getenv: baseEnv, APIKey: "key"}
				s := defaultManifestWireSeams()
				tweak(&d, &s)
				if _, _, err := wireManifestComputeWith(d, s); err == nil {
					t.Fatalf("%s: expected error", name)
				}
			})
		}
	})
}

func TestManifestLaneSharesWaveBudgetAndTelemetry(t *testing.T) {
	t.Parallel()
	shared, err := telemetryBuilder(bootEnv(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shared.shutdown(context.Background()) })

	b := &boot{adminMutation: &adminMutationRuntime{tel: shared, perReplicaConns: 4}}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	seams := defaultManifestWireSeams()
	d := waveLaneBootDeps{
		Boot:   b,
		Getenv: bootEnv(map[string]string{pgpools.ReadDSNEnv: manifestTestDSN}),
		APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			t.Fatal("buildTelemetry called despite existing boot telemetry")
			return nil, nil
		},
	}
	if _, missing, err := wireManifestComputeWith(d, seams); err != nil || len(missing) != 0 {
		t.Fatalf("wireManifestComputeWith = (missing=%v, err=%v), want wired", missing, err)
	}
	if _, missing, err := wireManifestComputeWith(waveLaneBootDeps{}, defaultManifestWireSeams()); err != nil || len(missing) != 1 {
		t.Fatalf("nil getenv/key = (missing=%v, err=%v), want missing shared key", missing, err)
	}
}
