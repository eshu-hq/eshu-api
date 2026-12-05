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
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

func TestWaveLaneBootDepsOpenPrimaryPoolAndSharedState(t *testing.T) {
	t.Parallel()

	t.Run("openPrimaryPool enforces cumulative budget and fail-closed preconditions", func(t *testing.T) {
		t.Parallel()
		share := poolbudget.PrimaryPerReplicaShare()
		b := &boot{
			adminMutation:             &adminMutationRuntime{perReplicaConns: 10},
			deltaUnionPerReplicaConns: 20,
			contentReader:             &contentReaderRuntime{},
		}
		if got := contentReaderPerReplicaConns(nil); got != 0 {
			t.Fatalf("contentReaderPerReplicaConns(nil) = %d, want 0", got)
		}
		if got := contentReaderPerReplicaConns(b); got != 0 {
			t.Fatalf("contentReaderPerReplicaConns(nil db) = %d, want 0", got)
		}
		stubDB := &sql.DB{}
		stubDB.SetMaxOpenConns(14)
		b.contentReader.db = stubDB
		if got := contentReaderPerReplicaConns(b); got != 14 {
			t.Fatalf("contentReaderPerReplicaConns(14) = %d, want 14", got)
		}

		// Nil boot state fails closed rather than succeeding against a zero sum.
		if _, err := (waveLaneBootDeps{}).openPrimaryPool("solo", 2, func() (func(context.Context), error) {
			return func(context.Context) {}, nil
		}); err == nil {
			t.Fatal("nil-state openPrimaryPool succeeded, want error")
		}

		deps := newWaveLaneBootDeps(b, nil, nil, "", nil, nil, nil)
		if _, err := deps.openPrimaryPool("   ", 2, func() (func(context.Context), error) {
			return func(context.Context) {}, nil
		}); err == nil {
			t.Fatal("empty name succeeded, want error")
		}
		if _, err := deps.openPrimaryPool("manifest", 0, func() (func(context.Context), error) {
			return func(context.Context) {}, nil
		}); err == nil {
			t.Fatal("non-positive conns succeeded, want error")
		}
		if _, err := deps.openPrimaryPool("manifest", 2, nil); err == nil {
			t.Fatal("nil openFn succeeded, want error")
		}

		errOpen := errors.New("dial refused")
		if _, err := deps.openPrimaryPool("manifest", 2, func() (func(context.Context), error) {
			return nil, errOpen
		}); !errors.Is(err, errOpen) {
			t.Fatalf("openFn error = %v, want %v", err, errOpen)
		}
		if _, err := deps.openPrimaryPool("manifest", 2, func() (func(context.Context), error) {
			return nil, nil
		}); err == nil {
			t.Fatal("nil closer succeeded, want error")
		}
		if len(b.wavePrimaryPools) != 0 || len(b.pools) != 0 {
			t.Fatalf("failed opens mutated boot: primary=%d pools=%d", len(b.wavePrimaryPools), len(b.pools))
		}

		total, err := deps.openPrimaryPool("manifest reader", 50, func() (func(context.Context), error) {
			return func(context.Context) {}, nil
		})
		if err != nil || total != poolbudget.PrimaryLine(94).Total() {
			t.Fatalf("first openPrimaryPool = (%d, %v), want (%d, nil)", total, err, poolbudget.PrimaryLine(94).Total())
		}
		if len(b.wavePrimaryPools) != 1 || len(b.pools) != 1 {
			t.Fatalf("boot state after first open: primary=%d pools=%d, want 1/1", len(b.wavePrimaryPools), len(b.pools))
		}

		var overDialed bool
		over := share - 94 + 1
		if _, err := deps.openPrimaryPool("correlations reader", over, func() (func(context.Context), error) {
			overDialed = true
			return func(context.Context) {}, nil
		}); err == nil {
			t.Fatalf("overflow openPrimaryPool (%d) succeeded, want error", over)
		}
		if overDialed {
			t.Fatal("overflow openPrimaryPool invoked openFn before rejecting budget")
		}
		if len(b.wavePrimaryPools) != 1 || len(b.pools) != 1 {
			t.Fatalf("overflow mutated boot: primary=%d pools=%d, want 1/1", len(b.wavePrimaryPools), len(b.pools))
		}

		total, err = deps.openPrimaryPool("correlations reader", share-94, func() (func(context.Context), error) {
			return func(context.Context) {}, nil
		})
		if err != nil || total != poolbudget.PrimaryLine(share).Total() {
			t.Fatalf("exact-share openPrimaryPool = (%d, %v), want (%d, nil)", total, err, poolbudget.PrimaryLine(share).Total())
		}
	})

	t.Run("registerNonPrimaryCloser and sharedState fail closed and memoize per boot", func(t *testing.T) {
		t.Parallel()
		if err := (waveLaneBootDeps{}).registerNonPrimaryCloser("http", func(context.Context) {}); err == nil {
			t.Fatal("nil-state registerNonPrimaryCloser succeeded, want error")
		}
		if _, err := (waveLaneBootDeps{}).sharedState("k", func() (any, error) { return 1, nil }); err == nil {
			t.Fatal("nil-state sharedState succeeded, want error")
		}

		b := &boot{}
		deps := newWaveLaneBootDeps(b, nil, nil, "", nil, nil, nil)
		if err := deps.registerNonPrimaryCloser(" ", func(context.Context) {}); err == nil {
			t.Fatal("empty closer name succeeded, want error")
		}
		if err := deps.registerNonPrimaryCloser("http", nil); err == nil {
			t.Fatal("nil closeFn succeeded, want error")
		}
		if err := deps.registerNonPrimaryCloser("http", func(context.Context) {}); err != nil {
			t.Fatalf("registerNonPrimaryCloser error = %v", err)
		}
		if b.waveNonPrimaryClosers != 1 || len(b.pools) != 1 {
			t.Fatalf("nonPrimary=%d pools=%d, want 1/1", b.waveNonPrimaryClosers, len(b.pools))
		}

		if _, err := deps.sharedState(" ", func() (any, error) { return 1, nil }); err == nil {
			t.Fatal("empty key succeeded, want error")
		}
		if _, err := deps.sharedState("k", nil); err == nil {
			t.Fatal("nil initFn succeeded, want error")
		}
		errInit := errors.New("init failed")
		if _, err := deps.sharedState("k", func() (any, error) { return nil, errInit }); !errors.Is(err, errInit) {
			t.Fatalf("sharedState error = %v, want %v", err, errInit)
		}
		var calls int
		v1, err := deps.sharedState("corr", func() (any, error) {
			calls++
			return "shared-pool", nil
		})
		if err != nil || v1 != "shared-pool" {
			t.Fatalf("first sharedState = (%v, %v), want shared-pool", v1, err)
		}
		v2, err := deps.sharedState("corr", func() (any, error) {
			calls++
			return "other", nil
		})
		if err != nil || v2 != "shared-pool" || calls != 1 {
			t.Fatalf("second sharedState = (%v, %v, calls=%d), want shared-pool/1", v2, err, calls)
		}
	})
}

func TestWaveLaneBootDepsTelemetryAndEnforcedApply(t *testing.T) {
	t.Parallel()

	t.Run("waveTelemetry fails closed on nil state, reuses prior lane, caches once", func(t *testing.T) {
		t.Parallel()
		if _, _, err := (waveLaneBootDeps{}).waveTelemetry(); err == nil {
			t.Fatal("nil-state waveTelemetry succeeded, want error")
		}
		if got := existingWaveTelemetry(nil); got != nil {
			t.Fatalf("existingWaveTelemetry(nil) = %v, want nil", got)
		}
		want := &telemetry{}
		priorCases := []*boot{
			{libraryAuth: &libraryAuth{telemetry: want}},
			{adminMutation: &adminMutationRuntime{tel: want}},
			{collectorFailureReader: &collectorFailureReaderRuntime{tel: want}},
			{supplyChainReader: &supplyChainReaderRuntime{tel: want}},
			{supplyChainSuppressionWriter: &supplyChainSuppressionWriterRuntime{tel: want}},
			{codeFlowReader: &codeFlowReaderRuntime{tel: want}},
			{codeStores: &codeStoresRuntime{tel: want}},
			{statusReader: &statusReaderRuntime{tel: want}},
			{impactReader: &impactReaderRuntime{tel: want}},
			{repositoriesReader: &repositoriesReaderRuntime{tel: want}},
			{findingsReader: &findingsReaderRuntime{tel: want}},
			{packageRegistryReader: &packageRegistryReaderRuntime{tel: want}},
			{contentReader: &contentReaderRuntime{tel: want}},
		}
		for i, b := range priorCases {
			tel, owned, err := (waveLaneBootDeps{state: b}).waveTelemetry()
			if err != nil || owned || tel != want {
				t.Fatalf("priorCase[%d] = (%p, %v, %v), want (%p, false, nil)", i, tel, owned, err, want)
			}
		}

		errBoom := errors.New("otel boom")
		bErr := &boot{}
		if _, _, err := (waveLaneBootDeps{
			state: bErr,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, errBoom
			},
		}).waveTelemetry(); !errors.Is(err, errBoom) {
			t.Fatalf("waveTelemetry error = %v, want %v", err, errBoom)
		}
		if bErr.waveTelemetry != nil || len(bErr.pools) != 0 {
			t.Fatalf("failed telemetry mutated boot: tel=%v pools=%d", bErr.waveTelemetry, len(bErr.pools))
		}

		b := &boot{}
		var builds int
		built := &telemetry{}
		deps := waveLaneBootDeps{
			state: b,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				builds++
				return built, nil
			},
		}
		tel1, owned1, err := deps.waveTelemetry()
		if err != nil || !owned1 || tel1 != built {
			t.Fatalf("first waveTelemetry = (%p, %v, %v), want (%p, true, nil)", tel1, owned1, err, built)
		}
		tel2, owned2, err := deps.waveTelemetry()
		if err != nil || owned2 || tel2 != built {
			t.Fatalf("second waveTelemetry = (%p, %v, %v), want (%p, false, nil)", tel2, owned2, err, built)
		}
		if builds != 1 || len(b.pools) != 1 || b.pools[0].name != otelProvidersCloser || b.waveNonPrimaryClosers != 1 {
			t.Fatalf("builds=%d pools=%d nonPrimary=%d, want 1/1/1", builds, len(b.pools), b.waveNonPrimaryClosers)
		}

		bDef := &boot{}
		telDef, ownedDef, err := (waveLaneBootDeps{
			state:  bDef,
			Getenv: func(string) string { return "" },
			Log:    slog.New(slog.DiscardHandler),
		}).waveTelemetry()
		if err != nil || !ownedDef || telDef == nil {
			t.Fatalf("default waveTelemetry = (%v, %v, %v), want non-nil owned", telDef, ownedDef, err)
		}
		bDef.pools[0].close(context.Background())
	})

	t.Run("applyWaveComputeLanes rejects unaccounted pool closer and post-wiring overflow", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://127.0.0.1:1", "")
		b := &boot{}
		wirers := map[api.WaveComputeLane]waveLaneWirer{
			api.WaveLaneManifest: func(d waveLaneBootDeps) (http.Handler, []string, error) {
				// Simulate a rogue leaf bypassing openPrimaryPool by calling b.opened directly.
				b.opened("unaccounted_pool", func(context.Context) {})
				return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
				}), nil, nil
			},
		}
		getenv := func(k string) string {
			if k == api.ManifestComputeEnvVar {
				return "1"
			}
			return ""
		}
		err := applyWaveComputeLanes(srv, wirers, newWaveLaneBootDeps(b, srv, getenv, "", nil, nil, nil))
		if err == nil || !strings.Contains(err.Error(), "without primary-line budget accounting") {
			t.Fatalf("unaccounted pool err = %v, want accounting refusal", err)
		}

		// Also prove post-wiring cumulative budget validation fails closed on overflow.
		bOver := &boot{
			wavePrimaryPools: []primaryLineTerm{{name: "overflow", conns: poolbudget.PrimaryPerReplicaShare() + 1}},
		}
		err = applyWaveComputeLanes(srv, nil, newWaveLaneBootDeps(bOver, srv, func(string) string { return "" }, "", nil, nil, nil))
		if err == nil || !strings.Contains(err.Error(), "post-wiring budget check") {
			t.Fatalf("post-wiring overflow err = %v, want post-wiring budget refusal", err)
		}
	})
}

func TestBuildRefusesWavePoolOverflowAndUnwindsOpenedPools(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer core.Close()

	// Exercise the real build() entrypoint: first Wave 2 lane opens a
	// valid primary-line pool, second overflows PrimaryPerReplicaShare(),
	// and build() must fail closed AND close the first pool on unwind.
	orig := waveLaneWirers
	t.Cleanup(func() { waveLaneWirers = orig })

	var firstClosed atomic.Int32
	share := poolbudget.PrimaryPerReplicaShare()
	waveLaneWirers = map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneManifest: func(d waveLaneBootDeps) (http.Handler, []string, error) {
			if _, err := d.openPrimaryPool("manifest reader", share, func() (func(context.Context), error) {
				return func(context.Context) { firstClosed.Add(1) }, nil
			}); err != nil {
				return nil, nil, err
			}
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}), nil, nil
		},
		api.WaveLaneIncident: func(d waveLaneBootDeps) (http.Handler, []string, error) {
			if _, err := d.openPrimaryPool("incident reader", 1, func() (func(context.Context), error) {
				return func(context.Context) {}, nil
			}); err != nil {
				return nil, nil, err
			}
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}), nil, nil
		},
	}

	t.Setenv(api.ManifestComputeEnvVar, "1")
	t.Setenv(api.IncidentComputeEnvVar, "1")
	s := newServer(core.URL, "key", nil)
	if _, err := s.build(); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
		t.Fatalf("build() with overflowing Wave 2 primary pool = %v, want primary-line budget error", err)
	}
	if firstClosed.Load() != 1 {
		t.Fatalf("first Wave 2 pool closed %d times on unwind, want 1", firstClosed.Load())
	}

	// Prove a rogue leaf calling b.opened directly also fails real build().
	waveLaneWirers = map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneManifest: func(d waveLaneBootDeps) (http.Handler, []string, error) {
			d.state.opened("rogue_pool", func(context.Context) {})
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}), nil, nil
		},
	}
	t.Setenv(api.IncidentComputeEnvVar, "")
	if _, err := s.build(); err == nil || !strings.Contains(err.Error(), "without primary-line budget accounting") {
		t.Fatalf("build() with unaccounted Wave 2 pool = %v, want accounting refusal", err)
	}
}
