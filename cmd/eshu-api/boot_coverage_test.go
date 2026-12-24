// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/searchread"
)

func TestBootDefensiveCoverageBranches(t *testing.T) {
	t.Run("g2Pure nil getenv and telemetry error", func(t *testing.T) {
		srv := api.NewServer("key")
		if err := applyG2PureCompute(srv, nil, "key", nil); err != nil {
			t.Fatalf("applyG2PureCompute(nil getenv) = %v", err)
		}
		orig := telemetryBuilder
		telemetryBuilder = func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errors.New("otel fail")
		}
		t.Cleanup(func() { telemetryBuilder = orig })
		b := &boot{api: srv}
		if err := applyG2PureComputeWith(b, srv, bootEnv(nil), "key", nil); err == nil || !strings.Contains(err.Error(), "otel fail") {
			t.Fatalf("applyG2PureComputeWith(otel fail) = %v", err)
		}
	})

	t.Run("unifiedAuthBoot nil guards and ready check", func(t *testing.T) {
		if got := newUnifiedAuthBoot(nil, "k", nil); got != nil {
			t.Fatalf("newUnifiedAuthBoot(nil) = %v, want nil", got)
		}
		var nilU *unifiedAuthBoot
		if deps := nilU.coreServeDeps(); deps.APIKey != "" {
			t.Fatalf("nil coreServeDeps = %+v, want zero", deps)
		}
		mux, err := newUnifiedMuxBuilder(nil, nil)(coreserve.CoreServeDeps{
			APIKey:                    "k",
			AuthEnforcementConfigured: true,
			Profile:                   coreserve.QueryProfile("production"),
		})
		if err != nil || mux == nil {
			t.Fatalf("newUnifiedMuxBuilder(nil, nil) = (%v, %v)", mux, err)
		}
		if err := unifiedReadyCheck(nil)(context.Background()); err == nil {
			t.Fatal("unifiedReadyCheck(nil) = nil, want error")
		}
		emptyPools := &boot{authPools: &authwrite.Pools{}}
		if err := unifiedReadyCheck(emptyPools)(context.Background()); err == nil || !strings.Contains(err.Error(), "not configured") {
			t.Fatalf("unifiedReadyCheck(emptyPools) = %v, want not configured", err)
		}
	})

	t.Run("searchBoot nil getenv, provider profiles nil, and ready path", func(t *testing.T) {
		srv := api.NewServer("key")
		if err := applySemanticSearchCompute(srv, nil, "key", nil, nil, nil); err != nil {
			t.Fatalf("applySemanticSearchCompute(nil getenv) = %v", err)
		}
		if searchProviderProfilesBlocked(nil) {
			t.Fatal("searchProviderProfilesBlocked(nil) = true, want false")
		}
		db := statusFakePool(t, 2)
		env := bootEnv(map[string]string{searchread.DSNEnv: "postgres://ro@localhost/eshu"})
		src := (&countingSearchSource{reader: &searchReader{DB: db}}).source
		if err := applySemanticSearchComputeUnified(srv, env, "key", src, searchMuxWithUnified(nil), nil, nil); err != nil {
			t.Fatalf("applySemanticSearchComputeUnified(ready) = %v", err)
		}
	})

	t.Run("semanticBoot unified builder and absent DSN", func(t *testing.T) {
		u := &unifiedAuthBoot{
			apiKey: "key",
			scoped: coreserve.ScopedTokenAuth{EnforcementConfigured: true},
		}
		builder := semanticMuxBuilderWithUnified(u)
		h, err := builder(bootEnv(nil), "key", statusFakePool(t, 2), nil, discardLog())
		if err != nil || h == nil {
			t.Fatalf("semanticMuxBuilderWithUnified = (%v, %v)", h, err)
		}
		b := &boot{findingsReader: &findingsReaderRuntime{}}
		h2, missing, err := wireSemanticComputeWith(waveLaneBootDeps{
			Boot:   b,
			Getenv: bootEnv(nil),
			APIKey: "key",
		}, findingsLaneReader, buildSemanticMux)
		if err != nil || h2 != nil || len(missing) != 1 || !strings.Contains(missing[0], findingsread.DSNEnv) {
			t.Fatalf("absent DSN semantic = (%v, %v, %v)", h2, missing, err)
		}
	})

	t.Run("imagesBoot nil boot, unified builder, and nil getenv", func(t *testing.T) {
		deps := imagesMuxDeps(nil, "key", nil, nil, discardLog())
		if deps.Getenv("anything") != "" {
			t.Fatal("imagesMuxDeps(nil) leaked env")
		}
		u := &unifiedAuthBoot{
			apiKey: "key",
			scoped: coreserve.ScopedTokenAuth{EnforcementConfigured: true},
		}
		rt := imagesRuntimeFor(waveLaneBootDeps{
			Boot: &boot{unifiedAuth: u},
		})
		if rt == nil || rt.buildMux == nil {
			t.Fatal("imagesRuntimeFor(unified) returned nil")
		}
		rtNil := imagesRuntimeFor(waveLaneBootDeps{})
		if rtNil == nil {
			t.Fatal("imagesRuntimeFor(nil boot) returned nil")
		}
		if _, missing, err := wireImagesCompute(waveLaneBootDeps{
			Getenv: bootEnv(map[string]string{graphread.EnvURI: ""}),
			APIKey: "key",
		}); err != nil || len(missing) != 1 {
			t.Fatalf("wireImagesCompute(absent URI) = (%v, %v)", missing, err)
		}
	})

	t.Run("laneReader nil guards for codeowners and compare", func(t *testing.T) {
		if _, missing, err := codeownersLaneReader(nil); err != nil || len(missing) != 1 {
			t.Fatalf("codeownersLaneReader(nil) = (%v, %v)", missing, err)
		}
		if _, missing, err := codeownersLaneReader(func() (*codeownersReader, []string, error) {
			return &codeownersReader{}, nil, nil
		}); err != nil || len(missing) != 1 {
			t.Fatalf("codeownersLaneReader(nil DB) = (%v, %v)", missing, err)
		}
		if _, missing, err := compareLaneReader(nil); err != nil || len(missing) != 1 {
			t.Fatalf("compareLaneReader(nil) = (%v, %v)", missing, err)
		}
		if _, missing, err := compareLaneReader(func() (*compareReader, []string, error) {
			return &compareReader{}, nil, nil
		}); err != nil || len(missing) != 1 {
			t.Fatalf("compareLaneReader(nil DB) = (%v, %v)", missing, err)
		}
	})

	t.Run("workloads and incidents nil-boot / absent-store guards", func(t *testing.T) {
		if _, missing, err := wireWorkloadsContextWaveLane(waveLaneBootDeps{
			Getenv: bootEnv(nil),
			APIKey: "key",
		}); err != nil || len(missing) == 0 {
			t.Fatalf("wireWorkloadsContextWaveLane(absent stores) = (%v, %v)", missing, err)
		}
		if _, missing, err := wireIncidentCompute(waveLaneBootDeps{
			Getenv: bootEnv(nil),
			APIKey: "key",
		}); err != nil || len(missing) == 0 {
			t.Fatalf("wireIncidentCompute(absent stores) = (%v, %v)", missing, err)
		}
		if err := applyUnifiedAuthBoot(nil, api.NewServer("key"), bootEnv(map[string]string{
			api.UnifiedAuthEnvVar: "1",
		}), "key", nil, discardLog()); err == nil {
			t.Fatal("applyUnifiedAuthBoot(nil lib) = nil, want error")
		}
	})
}
