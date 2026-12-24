// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

func TestWaveLaneBootDepsValidateCurrentPrimaryLine(t *testing.T) {
	t.Parallel()

	share := poolbudget.PrimaryPerReplicaShare()

	t.Run("nil boot or zero open pools passes cleanly", func(t *testing.T) {
		t.Parallel()
		if err := (waveLaneBootDeps{}).validateCurrentPrimaryLine(); err != nil {
			t.Fatalf("nil boot = %v, want nil", err)
		}
		if err := (waveLaneBootDeps{Boot: &boot{}}).validateCurrentPrimaryLine(); err != nil {
			t.Fatalf("empty boot = %v, want nil", err)
		}
	})

	t.Run("exact share passes and one over share refuses", func(t *testing.T) {
		t.Parallel()
		// Cohesive boot (#889): validateCurrentPrimaryLine sums
		// only the shared pg pools demand plus recorded Wave
		// terms; per-reader DB ceilings no longer enter the sum.
		b := &boot{
			pgPools:          stagedPGRead(stagedDB(t, 10)),
			wavePrimaryPools: []primaryLineTerm{{name: "manifest reader", conns: share - 10}},
			findingsReader:   &findingsReaderRuntime{db: stagedDB(t, 10)},
		}
		if err := (waveLaneBootDeps{Boot: b}).validateCurrentPrimaryLine(); err != nil {
			t.Fatalf("exact share = %v, want nil", err)
		}
		b.pgPools = stagedPGRead(stagedDB(t, 11))
		err := (waveLaneBootDeps{Boot: b}).validateCurrentPrimaryLine()
		if err == nil || !strings.Contains(err.Error(), "pg pools 11") || !strings.Contains(err.Error(), "manifest reader") {
			t.Fatalf("overflow = %v, want primary-line refusal naming pg pools 11 and manifest reader", err)
		}
	})
}

func TestWireWaveComputeLane_LazyReaderReuseOverflowRefused(t *testing.T) {
	t.Parallel()

	share := poolbudget.PrimaryPerReplicaShare()
	halfPlus := share/2 + 1 // two pools of this size exceed share by 2

	// Cohesive boot (#889): lazily warming any earlier reader
	// surfaces the one shared pg pool; validateCurrentPrimaryLine
	// after the wirer must see that pool's staged ceiling.
	cases := []struct {
		name     string
		openLazy func(*boot, *sql.DB)
	}{
		{
			name:     "statusReader",
			openLazy: func(b *boot, db *sql.DB) { b.statusReader = &statusReaderRuntime{db: db} },
		},
		{
			name:     "findingsReader",
			openLazy: func(b *boot, db *sql.DB) { b.findingsReader = &findingsReaderRuntime{db: db} },
		},
		{
			name:     "impactReader",
			openLazy: func(b *boot, db *sql.DB) { b.impactReader = &impactReaderRuntime{db: db} },
		},
		{
			name:     "supplyChainReader",
			openLazy: func(b *boot, db *sql.DB) { b.supplyChainReader = &supplyChainReaderRuntime{db: db} },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := &boot{
				wavePrimaryPools: []primaryLineTerm{{name: "evidence reader", conns: halfPlus}},
			}
			srv := api.NewServer("key")
			lazyDB := stagedDB(t, halfPlus)
			wirers := map[api.WaveComputeLane]waveLaneWirer{
				api.WaveLaneCloudRuntimeDrift: func(deps waveLaneBootDeps) (http.Handler, []string, error) {
					// Simulate a wirer lazily warming an earlier
					// reader over the shared pg pool, whose demand
					// wavePrimaryPools alone does not see.
					tc.openLazy(deps.Boot, lazyDB)
					deps.Boot.pgPools = stagedPGRead(lazyDB)
					return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						w.WriteHeader(http.StatusOK)
					}), nil, nil
				},
			}
			env := bootEnv(nil)
			err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
				Boot:   b,
				Server: srv,
				Getenv: env,
			})
			if err == nil {
				t.Fatalf("applyWaveComputeLanes with lazy %s overflow succeeded, want refusal", tc.name)
			}
			if !strings.Contains(err.Error(), string(api.WaveLaneCloudRuntimeDrift)) ||
				!strings.Contains(err.Error(), "pg pools") ||
				!strings.Contains(err.Error(), "evidence reader") {
				t.Fatalf("error = %v, want refusal naming lane, pg pools, and evidence reader", err)
			}
		})
	}

	t.Run("overflow caught even when wirer returns missing after opening lazy pool", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			wavePrimaryPools: []primaryLineTerm{{name: "evidence reader", conns: halfPlus}},
		}
		srv := api.NewServer("key")
		lazyDB := stagedDB(t, halfPlus)
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneEvidenceBundle: func(deps waveLaneBootDeps) (http.Handler, []string, error) {
				deps.Boot.statusReader = &statusReaderRuntime{db: lazyDB}
				deps.Boot.pgPools = stagedPGRead(lazyDB)
				return nil, []string{"probe failed"}, nil
			},
		}
		env := bootEnv(nil)
		err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
			Boot:   b,
			Server: srv,
			Getenv: env,
		})
		if err == nil || !strings.Contains(err.Error(), "pg pools") {
			t.Fatalf("error = %v, want primary-line overflow refusal naming pg pools", err)
		}
	})
}

func stubPoolWithMaxOpen(n int) *sql.DB {
	db := &sql.DB{}
	db.SetMaxOpenConns(n)
	return db
}

func TestLazyReaderReusePreservesExistingWaveTelemetry(t *testing.T) {
	t.Parallel()

	existing := &telemetry{}
	cases := []struct {
		name string
		run  func(*boot, func(func(string) string, *slog.Logger) (*telemetry, error)) (*telemetry, bool, error)
	}{
		{
			name: "findingsReader",
			run: func(b *boot, build func(func(string) string, *slog.Logger) (*telemetry, error)) (*telemetry, bool, error) {
				rt := newFindingsReaderRuntime(b, b.api, bootEnv(nil), nil)
				rt.buildTelemetry = build
				return rt.laneTelemetry()
			},
		},
		{
			name: "statusReader",
			run: func(b *boot, build func(func(string) string, *slog.Logger) (*telemetry, error)) (*telemetry, bool, error) {
				rt := newStatusReaderRuntime(b, b.api, bootEnv(nil), nil)
				rt.buildTelemetry = build
				return rt.laneTelemetry()
			},
		},
		{
			name: "impactReader",
			run: func(b *boot, build func(func(string) string, *slog.Logger) (*telemetry, error)) (*telemetry, bool, error) {
				rt := newImpactReaderRuntime(b, b.api, bootEnv(nil), nil)
				rt.buildTelemetry = build
				return rt.laneTelemetry()
			},
		},
		{
			name: "supplyChainReader",
			run: func(b *boot, build func(func(string) string, *slog.Logger) (*telemetry, error)) (*telemetry, bool, error) {
				rt := newSupplyChainReaderRuntime(b, b.api, bootEnv(nil), nil)
				rt.buildTelemetry = build
				return rt.laneTelemetry()
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("key")
			b := &boot{
				api:           srv,
				waveTelemetry: existing,
			}
			buildCalls := 0
			tel, owned, err := tc.run(b, func(func(string) string, *slog.Logger) (*telemetry, error) {
				buildCalls++
				return &telemetry{}, nil
			})
			if err != nil {
				t.Fatalf("laneTelemetry() error = %v", err)
			}
			if tel != existing {
				t.Fatalf("laneTelemetry() = %p, want existing waveTelemetry %p", tel, existing)
			}
			if owned {
				t.Fatalf("laneTelemetry() owned = true, want false so /metrics appender is preserved")
			}
			if buildCalls != 0 {
				t.Fatalf("buildTelemetry called %d times, want 0", buildCalls)
			}
			if len(b.pools) != 0 {
				t.Fatalf("b.pools len = %d, want 0 (no duplicate otel_providers closer)", len(b.pools))
			}
		})
	}
}
