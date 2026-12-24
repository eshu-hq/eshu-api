// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

func TestBuildConstructsLazyServicesReaderWithZeroDSNReadsWhenUnconfigured(t *testing.T) {
	// With no services DSN set (and no graph URI), build() must
	// pre-construct b.servicesReader before applyWaveComputeLanes
	// without opening a pool.
	t.Setenv(pgpools.ReadDSNEnv, "")
	t.Setenv(pgpools.ReadMaxConnsEnv, "4")

	var logBuf strings.Builder
	srv := newServer("key", slog.New(slog.NewJSONHandler(&logBuf, nil)))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build() with unset services DSN = %v, want nil", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	if b.servicesReader == nil {
		t.Fatal("b.servicesReader = nil after build(), want lazily constructed runtime")
	}
	if b.servicesReader.built || b.servicesReader.db != nil || b.servicesReader.tel != nil {
		t.Fatalf("unconfigured build() touched servicesReader state: built=%v db=%v tel=%v", b.servicesReader.built, b.servicesReader.db != nil, b.servicesReader.tel != nil)
	}

	// Sequential build() proves b.servicesReader is already non-nil
	// BEFORE applyWaveComputeLanes invokes wirers, and
	// applyPostWaveLanes reuses that same instance.
	var seenInWirer *servicesReaderRuntime
	prev, had := waveLaneWirers[api.WaveLaneWorkloadsContext]
	waveLaneWirers[api.WaveLaneWorkloadsContext] = func(deps waveLaneBootDeps) (http.Handler, []string, error) {
		seenInWirer = deps.Boot.servicesReader
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}), nil, nil
	}
	t.Cleanup(func() {
		if had {
			waveLaneWirers[api.WaveLaneWorkloadsContext] = prev
		} else {
			delete(waveLaneWirers, api.WaveLaneWorkloadsContext)
		}
	})

	b2, err := srv.build()
	if err != nil {
		t.Fatalf("build() with custom workloads wirer = %v", err)
	}
	t.Cleanup(func() { closePools(b2.closers(), poolCloseTimeout, nil) })
	if seenInWirer == nil {
		t.Fatal("deps.Boot.servicesReader was nil inside applyWaveComputeLanes wirer")
	}
	if b2.servicesReader != seenInWirer {
		t.Fatalf("b2.servicesReader = %p, want same pointer %p seen during applyWaveComputeLanes", b2.servicesReader, seenInWirer)
	}
}

func TestLazyServicesReaderReuseSharesOnePoolWithApplyServicesCompute(t *testing.T) {
	var logBuf strings.Builder
	srv := newServer("key", slog.New(slog.NewJSONHandler(&logBuf, nil)))
	apiSrv := api.NewServer("key")
	b := &boot{api: apiSrv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	env := bootEnv(map[string]string{
		pgpools.ReadDSNEnv: servicesReaderDSN,
	})
	// Cohesive boot (#889): the services reader serves from the
	// one shared read pool staged on the boot; reuse is the
	// memoized source over that pool.
	sharedDB := statusFakePool(t, 2)
	b.pgPools = stagedPGRead(sharedDB)
	rt := newServicesReaderRuntime(b, apiSrv, env, slog.New(slog.NewTextHandler(io.Discard, nil)))
	b.servicesReader = rt

	var waveReader *servicesReader
	wirers := map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneWorkloadsContext: func(deps waveLaneBootDeps) (http.Handler, []string, error) {
			r, missing, err := deps.Boot.servicesReader.source()
			waveReader = r
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}), missing, err
		},
	}
	if err := applyWaveComputeLanes(apiSrv, wirers, waveLaneBootDeps{
		Boot:   b,
		Server: apiSrv,
		Getenv: env,
		APIKey: "key",
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes = %v", err)
	}
	if waveReader == nil {
		t.Fatal("waveReader = nil, want ready reader")
	}

	t.Setenv(pgpools.ReadDSNEnv, servicesReaderDSN)
	graph := newGraphReadRuntime(b, env)
	if _, err := srv.applyPostWaveLanes(b, apiSrv, graph, &supplyChainChainSource{}); err != nil {
		t.Fatalf("applyPostWaveLanes = %v", err)
	}
	if b.servicesReader != rt {
		t.Fatalf("applyPostWaveLanes replaced b.servicesReader (%p != %p)", b.servicesReader, rt)
	}
	if !rt.built || rt.db != sharedDB || rt.reader != waveReader {
		t.Fatalf("built=%v db=%p reader=%p, want the memoized reader over the shared read pool %p", rt.built, rt.db, rt.reader, sharedDB)
	}
	if !strings.Contains(logBuf.String(), `"db_ready":true`) {
		t.Fatalf("logs = %s, want services compute lane wired with db_ready:true", logBuf.String())
	}
	if got := countClosersNamed(b, otelProvidersCloser); got != 1 {
		t.Fatalf("otel_providers closers = %d, want 1", got)
	}
}

func TestPrimaryLineChecksIncludeLazyServicesReader(t *testing.T) {
	t.Parallel()

	share := poolbudget.PrimaryPerReplicaShare()
	halfPlus := share/2 + 1

	// Cohesive boot (#889): reader runtimes no longer carry
	// per-lane budget terms; the shared pool demand enters the
	// primary line once as the "pg pools" base term.
	t.Run("validateCurrentPrimaryLine catches pg pools overflow", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			pgPools:          stagedPGRead(stubPoolWithMaxOpen(halfPlus)),
			wavePrimaryPools: []primaryLineTerm{{name: "manifest reader", conns: halfPlus}},
			servicesReader:   &servicesReaderRuntime{db: stubPoolWithMaxOpen(halfPlus)},
		}
		err := (waveLaneBootDeps{Boot: b}).validateCurrentPrimaryLine()
		if err == nil || !strings.Contains(err.Error(), "pg pools") || !strings.Contains(err.Error(), "manifest reader") {
			t.Fatalf("validateCurrentPrimaryLine() = %v, want overflow naming pg pools and manifest reader", err)
		}
	})

	t.Run("reservePrimaryLinePool counts pg pools", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			pgPools:        stagedPGRead(stubPoolWithMaxOpen(share - 1)),
			servicesReader: &servicesReaderRuntime{db: stubPoolWithMaxOpen(share - 1)},
		}
		_, err := (waveLaneBootDeps{Boot: b}).reservePrimaryLinePool("evidence reader", 2)
		if err == nil || !strings.Contains(err.Error(), "pg pools") || !strings.Contains(err.Error(), "evidence reader") {
			t.Fatalf("reservePrimaryLinePool() = %v, want overflow naming pg pools and evidence reader", err)
		}
	})

	t.Run("reservePrimaryLinePool counts pg pools for codeowners candidate", func(t *testing.T) {
		t.Parallel()
		b := &boot{pgPools: stagedPGRead(stubPoolWithMaxOpen(share - 1))}
		_, err := (waveLaneBootDeps{Boot: b}).reservePrimaryLinePool("codeowners reader", 2)
		if err == nil || !strings.Contains(err.Error(), "pg pools") || !strings.Contains(err.Error(), "codeowners reader") {
			t.Fatalf("reservePrimaryLinePool() = %v, want overflow naming pg pools and codeowners reader", err)
		}
	})

	t.Run("reservePrimaryLinePool counts pg pools for compare candidate", func(t *testing.T) {
		t.Parallel()
		b := &boot{pgPools: stagedPGRead(stubPoolWithMaxOpen(share - 1))}
		_, err := (waveLaneBootDeps{Boot: b}).reservePrimaryLinePool("compare reader", 2)
		if err == nil || !strings.Contains(err.Error(), "pg pools") || !strings.Contains(err.Error(), "compare reader") {
			t.Fatalf("reservePrimaryLinePool() = %v, want overflow naming pg pools and compare reader", err)
		}
	})

	t.Run("postServicesPrimaryLineTerms counts pg pools demand once", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			pgPools:        stagedPGRead(stubPoolWithMaxOpen(10)),
			servicesReader: &servicesReaderRuntime{db: stubPoolWithMaxOpen(10)},
		}
		postTerms := postServicesPrimaryLineTerms(b, "wave5 reader", 2)
		pgDemand := 0
		for _, term := range postTerms {
			if term.name == "pg pools" {
				pgDemand += term.conns
			}
			if term.name == "services reader" {
				t.Fatalf("postServicesPrimaryLineTerms carries a services reader term: %+v", postTerms)
			}
		}
		if pgDemand != 10 {
			t.Fatalf("summed pg pools demand = %d, want 10 counted once in %+v", pgDemand, postTerms)
		}
		if last := postTerms[len(postTerms)-1]; last != (primaryLineTerm{name: "wave5 reader", conns: 2}) {
			t.Fatalf("candidate term = %+v, want wave5 reader 2 last", last)
		}
	})
}

func TestLazyServicesReaderTelemetrySharing(t *testing.T) {
	t.Parallel()

	t.Run("waveTelemetry, bootTelemetry, codeowners, and compare reuse lazy servicesReader.tel", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

		var builds atomic.Int32
		b.pgPools = stagedPGRead(statusFakePool(t, 2))
		rt := newServicesReaderRuntime(b, srv, servicesReaderEnv(nil), nil)
		rt.buildTelemetry = func(g func(string) string, l *slog.Logger) (*telemetry, error) {
			builds.Add(1)
			return telemetryBuilder(g, l)
		}
		b.servicesReader = rt

		if _, missing, err := rt.source(); err != nil || len(missing) != 0 {
			t.Fatalf("servicesReader.source() = (%v, %v)", missing, err)
		}
		if rt.tel == nil {
			t.Fatal("rt.tel = nil after source()")
		}
		if got := existingWaveTelemetry(b); got != rt.tel {
			t.Fatalf("existingWaveTelemetry() = %p, want %p", got, rt.tel)
		}
		if got := existingBootTelemetry(b); got != rt.tel {
			t.Fatalf("existingBootTelemetry() = %p, want %p", got, rt.tel)
		}

		waveTel, owned, err := (waveLaneBootDeps{
			Boot:   b,
			Getenv: bootEnv(nil),
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				builds.Add(1)
				return &telemetry{}, nil
			},
		}).waveTelemetry()
		if err != nil || owned || waveTel != rt.tel {
			t.Fatalf("waveTelemetry() = (%p, %v, %v), want (%p, false, nil)", waveTel, owned, err, rt.tel)
		}

		coRT := newCodeownersReaderRuntime(b, srv, bootEnv(nil), nil)
		coRT.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			builds.Add(1)
			return &telemetry{}, nil
		}
		coTel, coOwned, err := coRT.laneTelemetry()
		if err != nil || coOwned || coTel != rt.tel {
			t.Fatalf("codeowners laneTelemetry() = (%p, %v, %v), want (%p, false, nil)", coTel, coOwned, err, rt.tel)
		}

		cmpRT := newCompareReaderRuntime(b, srv, bootEnv(nil), nil)
		cmpRT.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			builds.Add(1)
			return &telemetry{}, nil
		}
		cmpTel, cmpOwned, err := cmpRT.laneTelemetry()
		if err != nil || cmpOwned || cmpTel != rt.tel {
			t.Fatalf("compare laneTelemetry() = (%p, %v, %v), want (%p, false, nil)", cmpTel, cmpOwned, err, rt.tel)
		}

		if builds.Load() != 1 {
			t.Fatalf("telemetry builds = %d, want 1", builds.Load())
		}
		if got := countClosersNamed(b, otelProvidersCloser); got != 1 {
			t.Fatalf("otel_providers closers = %d, want 1", got)
		}
	})

	t.Run("lazy servicesReader reuses earlier b.waveTelemetry", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("key")
		existing, err := telemetryBuilder(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("telemetryBuilder: %v", err)
		}
		t.Cleanup(func() { existing.shutdown(context.Background()) })

		b := &boot{api: srv, waveTelemetry: existing}
		b.opened(otelProvidersCloser, existing.shutdown)
		b.pgPools = stagedPGRead(statusFakePool(t, 2))
		rt := newServicesReaderRuntime(b, srv, servicesReaderEnv(nil), nil)
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			t.Fatal("buildTelemetry called despite existing b.waveTelemetry")
			return nil, nil
		}
		if _, missing, err := rt.source(); err != nil || len(missing) != 0 {
			t.Fatalf("servicesReader.source() = (%v, %v)", missing, err)
		}
		if rt.tel != existing {
			t.Fatalf("rt.tel = %p, want existing waveTelemetry %p", rt.tel, existing)
		}
		if got := countClosersNamed(b, otelProvidersCloser); got != 1 {
			t.Fatalf("otel_providers closers = %d, want 1", got)
		}
	})

	t.Run("waveTelemetry takes precedence over servicesReader.tel when both exist", func(t *testing.T) {
		t.Parallel()
		tWave := &telemetry{}
		tSvc := &telemetry{}
		b := &boot{
			waveTelemetry:  tWave,
			servicesReader: &servicesReaderRuntime{tel: tSvc},
		}
		if got := existingWaveTelemetry(b); got != tWave {
			t.Fatalf("existingWaveTelemetry() = %p, want waveTelemetry %p", got, tWave)
		}
		if got := existingBootTelemetry(b); got != tWave {
			t.Fatalf("existingBootTelemetry() = %p, want waveTelemetry %p", got, tWave)
		}
		if got := existingPostServicesTelemetry(b); got != tWave {
			t.Fatalf("existingPostServicesTelemetry() = %p, want waveTelemetry %p", got, tWave)
		}
	})
}
