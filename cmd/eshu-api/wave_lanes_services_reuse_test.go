// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
)

func TestBuildConstructsLazyServicesReaderWithZeroDSNReadsWhenOff(t *testing.T) {
	// Invalid DSN must not be read when all flags are OFF, yet build()
	// must pre-construct b.servicesReader before applyWaveComputeLanes.
	t.Setenv(servicesread.DSNEnv, ":::bogus:::")
	t.Setenv(api.ServicesComputeEnvVar, "")
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}

	var logBuf strings.Builder
	srv := newServer("https://core:8443", "key", slog.New(slog.NewJSONHandler(&logBuf, nil)))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build() with OFF flags and invalid services DSN = %v, want nil", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	if b.servicesReader == nil {
		t.Fatal("b.servicesReader = nil after build(), want lazily constructed runtime")
	}
	if b.servicesReader.built || b.servicesReader.db != nil || b.servicesReader.tel != nil {
		t.Fatalf("OFF build() touched servicesReader state: built=%v db=%v tel=%v", b.servicesReader.built, b.servicesReader.db != nil, b.servicesReader.tel != nil)
	}
	if len(b.pools) != 0 {
		t.Fatalf("OFF build() opened %d pools, want 0", len(b.pools))
	}

	// Sequential build() with a Wave 2 wirer active proves b.servicesReader
	// is already non-nil BEFORE applyWaveComputeLanes invokes wirers, and
	// applyPostWaveLanes reuses that same instance.
	t.Setenv(api.WorkloadsContextComputeEnvVar, "1")
	var seenInWirer *servicesReaderRuntime
	waveLaneWirers[api.WaveLaneWorkloadsContext] = func(deps waveLaneBootDeps) (http.Handler, []string, error) {
		seenInWirer = deps.Boot.servicesReader
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}), nil, nil
	}
	t.Cleanup(func() { delete(waveLaneWirers, api.WaveLaneWorkloadsContext) })

	b2, err := srv.build()
	if err != nil {
		t.Fatalf("build() with workloads flag ON = %v", err)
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
	t.Setenv(api.ServicesComputeEnvVar, "1")
	t.Setenv(api.WorkloadsContextComputeEnvVar, "1")

	var logBuf strings.Builder
	srv := newServer("https://core:8443", "key", slog.New(slog.NewJSONHandler(&logBuf, nil)))
	apiSrv := api.NewServer("https://core:8443", "key")
	b := &boot{api: apiSrv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	env := bootEnv(map[string]string{
		api.WorkloadsContextComputeEnvVar: "1",
		api.ServicesComputeEnvVar:         "1",
		servicesread.DSNEnv:               servicesReaderDSN,
	})
	rt := newServicesReaderRuntime(b, apiSrv, env, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var opens, probes atomic.Int32
	rt.open = func(cfg servicesread.Config, _ servicesread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return statusFakePool(t, cfg.MaxConns()), nil
	}
	rt.probe = func(context.Context, *sql.DB) (servicesread.Report, error) {
		probes.Add(1)
		return servicesread.Report{Verdict: servicesread.VerdictCompatible}, nil
	}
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

	graph := newGraphReadRuntime(b, env)
	if _, err := srv.applyPostWaveLanes(b, apiSrv, graph, &supplyChainChainSource{}); err != nil {
		t.Fatalf("applyPostWaveLanes = %v", err)
	}
	if b.servicesReader != rt {
		t.Fatalf("applyPostWaveLanes replaced b.servicesReader (%p != %p)", b.servicesReader, rt)
	}
	if opens.Load() != 1 || probes.Load() != 1 {
		t.Fatalf("opens=%d probes=%d, want 1 and 1 (idempotent reuse)", opens.Load(), probes.Load())
	}
	if !strings.Contains(logBuf.String(), `"db_ready":true`) {
		t.Fatalf("logs = %s, want services compute lane wired with db_ready:true", logBuf.String())
	}
	if got := countClosersNamed(b, servicesReadPoolCloser); got != 1 {
		t.Fatalf("services_read_pool closers = %d, want 1", got)
	}

	for _, lane := range []api.WaveComputeLane{
		api.WaveLaneFactSchemaVersions,
		api.WaveLaneFactSchemaVersionsKind,
		api.WaveLaneImages,
		api.WaveLaneImagesTagHistory,
		api.WaveLaneInvestigationWorkflows,
		api.WaveLaneInvestigationWorkflowsResolve,
		api.WaveLaneQueryPlaybooks,
		api.WaveLaneQueryPlaybooksResolve,
		api.WaveLaneRelationshipsCatalog,
		api.WaveLaneRelationshipsEdges,
		api.WaveLaneReportBundleCapture,
		api.WaveLaneReportBundleValidate,
		api.WaveLaneSemanticCodeHints,
		api.WaveLaneSemanticDocumentationObservations,
		api.WaveLaneWorkloadsContext,
		api.WaveLaneWorkloadsStory,
	} {
		if waveLaneWirers[lane] != nil {
			t.Errorf("waveLaneWirers[%s] must stay nil in Unit 1A", lane)
		}
	}
}

func TestPrimaryLineChecksIncludeLazyServicesReader(t *testing.T) {
	t.Parallel()

	share := poolbudget.PrimaryPerReplicaShare()
	halfPlus := share/2 + 1

	t.Run("validateCurrentPrimaryLine catches lazy servicesReader overflow", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			wavePrimaryPools: []primaryLineTerm{{name: "manifest reader", conns: halfPlus}},
			servicesReader:   &servicesReaderRuntime{db: stubPoolWithMaxOpen(halfPlus)},
		}
		err := (waveLaneBootDeps{Boot: b}).validateCurrentPrimaryLine()
		if err == nil || !strings.Contains(err.Error(), "services reader") || !strings.Contains(err.Error(), "manifest reader") {
			t.Fatalf("validateCurrentPrimaryLine() = %v, want overflow naming services reader and manifest reader", err)
		}
	})

	t.Run("reservePrimaryLinePool counts lazy servicesReader", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			servicesReader: &servicesReaderRuntime{db: stubPoolWithMaxOpen(share - 1)},
		}
		_, err := (waveLaneBootDeps{Boot: b}).reservePrimaryLinePool("evidence reader", 2)
		if err == nil || !strings.Contains(err.Error(), "services reader") || !strings.Contains(err.Error(), "evidence reader") {
			t.Fatalf("reservePrimaryLinePool() = %v, want overflow naming services reader and evidence reader", err)
		}
	})

	t.Run("codeownersPrimaryLine counts lazy servicesReader", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			servicesReader: &servicesReaderRuntime{db: stubPoolWithMaxOpen(share - 1)},
		}
		rt := newCodeownersReaderRuntime(b, api.NewServer("http://core.invalid", "key"), codeownersReaderEnv(nil), nil)
		_, _, err := rt.source()
		if err == nil || !strings.Contains(err.Error(), "services reader") || !strings.Contains(err.Error(), "codeowners reader") {
			t.Fatalf("codeowners source() = %v, want overflow naming services reader and codeowners reader", err)
		}
	})

	t.Run("comparePrimaryLine counts lazy servicesReader", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			servicesReader: &servicesReaderRuntime{db: stubPoolWithMaxOpen(share - 1)},
		}
		rt := newCompareReaderRuntime(b, api.NewServer("http://core.invalid", "key"), compareReaderEnv(nil), nil)
		_, _, err := rt.source()
		if err == nil || !strings.Contains(err.Error(), "services reader") || !strings.Contains(err.Error(), "compare reader") {
			t.Fatalf("compare source() = %v, want overflow naming services reader and compare reader", err)
		}
	})

	t.Run("servicesPrimaryLine and postServicesPrimaryLineTerms do not double-count servicesReader", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			servicesReader: &servicesReaderRuntime{db: stubPoolWithMaxOpen(10)},
		}
		rt := b.servicesReader
		terms := rt.servicesPrimaryLine(10)
		count := 0
		for _, term := range terms {
			if term.name == "services reader" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("servicesPrimaryLine has %d services reader terms, want 1", count)
		}
		postTerms := postServicesPrimaryLineTerms(b, "wave5 reader", 2)
		postCount := 0
		for _, term := range postTerms {
			if term.name == "services reader" {
				postCount++
			}
		}
		if postCount != 1 {
			t.Fatalf("postServicesPrimaryLineTerms has %d services reader terms, want 1", postCount)
		}
	})
}

func TestLazyServicesReaderTelemetrySharing(t *testing.T) {
	t.Parallel()

	t.Run("waveTelemetry, bootTelemetry, codeowners, and compare reuse lazy servicesReader.tel", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.invalid", "key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

		var builds atomic.Int32
		rt := newServicesReaderRuntime(b, srv, servicesReaderEnv(nil), nil)
		rt.open = func(cfg servicesread.Config, _ servicesread.OpenOptions) (*sql.DB, error) {
			return statusFakePool(t, cfg.MaxConns()), nil
		}
		rt.probe = func(context.Context, *sql.DB) (servicesread.Report, error) {
			return servicesread.Report{Verdict: servicesread.VerdictCompatible}, nil
		}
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
		srv := api.NewServer("http://core.invalid", "key")
		existing, err := telemetryBuilder(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("telemetryBuilder: %v", err)
		}
		t.Cleanup(func() { existing.shutdown(context.Background()) })

		b := &boot{api: srv, waveTelemetry: existing}
		b.opened(otelProvidersCloser, existing.shutdown)
		rt := newServicesReaderRuntime(b, srv, servicesReaderEnv(nil), nil)
		rt.open = func(cfg servicesread.Config, _ servicesread.OpenOptions) (*sql.DB, error) {
			return statusFakePool(t, cfg.MaxConns()), nil
		}
		rt.probe = func(context.Context, *sql.DB) (servicesread.Report, error) {
			return servicesread.Report{Verdict: servicesread.VerdictCompatible}, nil
		}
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
