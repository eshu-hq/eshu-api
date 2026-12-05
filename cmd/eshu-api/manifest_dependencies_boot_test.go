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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/manifestread"
)

const manifestTestDSN = "postgres://muser:mpass@mhost.invalid:5432/mdb?sslmode=disable"

func TestManifestBootOffReadsNoDSNAndOpensNoPool(t *testing.T) {
	t.Parallel()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer core.Close()

	env := &recordingEnv{vars: map[string]string{
		manifestread.DSNEnv:      manifestTestDSN,
		manifestread.MaxConnsEnv: "not-an-int",
	}}
	srv := api.NewServer(core.URL, "key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key",
	}); err != nil {
		t.Fatalf("OFF boot err = %v", err)
	}
	for _, k := range env.read {
		if strings.HasPrefix(k, "ESHU_API_MANIFEST_READ_") {
			t.Fatalf("OFF boot read %s, want only flags", k)
		}
	}
	if len(b.closers()) != 0 {
		t.Fatalf("OFF boot opened %d pools, want 0", len(b.closers()))
	}
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1", "", "Bearer key"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("OFF status = %d, want 202 core forward", rec.Code)
	}
}

func TestManifestBootWireBranches(t *testing.T) {
	t.Parallel()

	t.Run("invalid query profile refuses boot", func(t *testing.T) {
		t.Parallel()
		_, _, err := wireManifestComputeWith(waveLaneBootDeps{
			Getenv: bootEnv(map[string]string{manifestQueryEnv: "minimal"}),
			APIKey: "key",
		}, defaultManifestWireSeams())
		if err == nil || !strings.Contains(err.Error(), "minimal") {
			t.Fatalf("err = %v, want query profile refusal", err)
		}
	})

	t.Run("empty api key returns missing without reading DSN", func(t *testing.T) {
		t.Parallel()
		env := &recordingEnv{vars: map[string]string{manifestread.DSNEnv: manifestTestDSN}}
		h, missing, err := wireManifestComputeWith(waveLaneBootDeps{Getenv: env.get}, defaultManifestWireSeams())
		if err != nil || h != nil || len(missing) != 1 || !strings.Contains(missing[0], "shared key") {
			t.Fatalf("got (%v, %v, %v), want missing shared key", h, missing, err)
		}
		for _, k := range env.read {
			if k == manifestread.DSNEnv {
				t.Fatalf("empty key read %s", k)
			}
		}
	})

	t.Run("bad config refuses boot without secret leak", func(t *testing.T) {
		t.Parallel()
		_, _, err := wireManifestComputeWith(waveLaneBootDeps{
			Getenv: bootEnv(map[string]string{manifestread.MaxConnsEnv: "4"}),
			APIKey: "key",
		}, defaultManifestWireSeams())
		if err == nil || !strings.Contains(err.Error(), manifestread.MaxConnsEnv) {
			t.Fatalf("err = %v, want config refusal", err)
		}
	})

	t.Run("unset DSN fails closed 503 with zero core calls", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		defer core.Close()
		srv := api.NewServer(core.URL, "key")
		b := &boot{api: srv}
		if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
			Boot: b, Server: srv, APIKey: "key",
			Getenv: bootEnv(map[string]string{api.ManifestComputeEnvVar: "1"}),
		}); err != nil {
			t.Fatalf("apply err = %v", err)
		}
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=r1", "", "Bearer key"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unset DSN = %d %q, want local 503", rec.Code, rec.Body.String())
		}
	})

	t.Run("pool budget overflow refuses boot", func(t *testing.T) {
		t.Parallel()
		_, _, err := wireManifestComputeWith(waveLaneBootDeps{
			Getenv: bootEnv(map[string]string{
				manifestread.DSNEnv:      manifestTestDSN,
				manifestread.MaxConnsEnv: "125",
			}),
			APIKey: "key",
		}, defaultManifestWireSeams())
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") || !strings.Contains(err.Error(), "manifest reader 125") {
			t.Fatalf("err = %v, want primary-line pool budget refusal", err)
		}
	})

	t.Run("incompatible, absent, and failed probe return missing and fail closed 503", func(t *testing.T) {
		t.Parallel()
		for name, probeFn := range map[string]func(context.Context, *sql.DB) (manifestread.Report, error){
			"incompatible": func(context.Context, *sql.DB) (manifestread.Report, error) {
				return manifestread.Report{Verdict: manifestread.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil
			},
			"absent": func(context.Context, *sql.DB) (manifestread.Report, error) {
				return manifestread.Report{Verdict: manifestread.VerdictAbsent, Missing: []string{"table fact_records"}}, nil
			},
			"failed": func(context.Context, *sql.DB) (manifestread.Report, error) {
				return manifestread.Report{}, context.DeadlineExceeded
			},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				core := screamingCore(t)
				defer core.Close()
				log, buf := bootLog()
				srv := api.NewServer(core.URL, "key")
				b := &boot{api: srv}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				seams := defaultManifestWireSeams()
				seams.probe = probeFn
				seams.buildMux = func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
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
						api.ManifestComputeEnvVar: "true",
						manifestread.DSNEnv:       manifestTestDSN,
					}),
				})
				if err != nil {
					t.Fatalf("apply err = %v", err)
				}
				if !strings.Contains(buf.String(), `"level":"WARN"`) {
					t.Errorf("logs = %s, want WARN for probe %s", buf.String(), name)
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
		core := screamingCore(t)
		defer core.Close()
		log, buf := bootLog()
		srv := api.NewServer(core.URL, "key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		seams := defaultManifestWireSeams()
		seams.probe = func(context.Context, *sql.DB) (manifestread.Report, error) {
			return manifestread.Report{Verdict: manifestread.VerdictCompatible}, nil
		}
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneManifest: func(d waveLaneBootDeps) (http.Handler, []string, error) {
				return wireManifestComputeWith(d, seams)
			},
		}
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot: b, Server: srv, APIKey: "key", Log: log,
			Getenv: bootEnv(map[string]string{
				api.ManifestComputeEnvVar: "1",
				manifestread.DSNEnv:       manifestTestDSN,
			}),
		})
		if err != nil {
			t.Fatalf("apply err = %v", err)
		}
		if !strings.Contains(buf.String(), `"msg":"manifest schema probe passed"`) {
			t.Errorf("logs = %s, want probe passed info", buf.String())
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
		baseEnv := bootEnv(map[string]string{manifestread.DSNEnv: manifestTestDSN})
		for name, tweak := range map[string]func(*waveLaneBootDeps, *manifestWireSeams){
			"telemetry": func(d *waveLaneBootDeps, _ *manifestWireSeams) {
				d.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
					return nil, errors.New("otel broken")
				}
			},
			"open": func(_ *waveLaneBootDeps, s *manifestWireSeams) {
				s.open = func(manifestread.Config, manifestread.OpenOptions) (*sql.DB, error) {
					return nil, errors.New("open broken")
				}
			},
			"mux": func(_ *waveLaneBootDeps, s *manifestWireSeams) {
				s.probe = func(context.Context, *sql.DB) (manifestread.Report, error) {
					return manifestread.Report{Verdict: manifestread.VerdictCompatible}, nil
				}
				s.buildMux = func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
					return nil, errors.New("mux broken")
				}
			},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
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
	seams := defaultManifestWireSeams()
	seams.probe = func(context.Context, *sql.DB) (manifestread.Report, error) {
		return manifestread.Report{Verdict: manifestread.VerdictCompatible}, nil
	}
	d := waveLaneBootDeps{
		Boot:   b,
		Getenv: bootEnv(map[string]string{manifestread.DSNEnv: manifestTestDSN}),
		APIKey: "key",
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
			t.Fatal("buildTelemetry called despite existing boot telemetry")
			return nil, nil
		},
	}
	if _, missing, err := wireManifestComputeWith(d, seams); err != nil || len(missing) != 0 {
		t.Fatalf("wireManifestComputeWith = (missing=%v, err=%v), want wired", missing, err)
	}
	if len(b.wavePrimaryPools) != 1 || b.wavePrimaryPools[0].name != manifestProbeRole || b.wavePrimaryPools[0].conns != manifestread.DefaultMaxConns {
		t.Fatalf("wavePrimaryPools = %+v, want manifest reader %d", b.wavePrimaryPools, manifestread.DefaultMaxConns)
	}
	if _, missing, err := wireManifestComputeWith(waveLaneBootDeps{}, defaultManifestWireSeams()); err != nil || len(missing) != 1 {
		t.Fatalf("nil getenv/key = (missing=%v, err=%v), want missing shared key", missing, err)
	}
}
