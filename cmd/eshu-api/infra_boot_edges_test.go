// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/infraread"
)

func TestInfraBootEdgeBranches(t *testing.T) {
	t.Parallel()

	if err := validateInfraQueryProfile(nil); err != nil {
		t.Fatalf("validateInfraQueryProfile(nil) = %v", err)
	}
	// Nil boot constructs an uncached runtime cleanly.
	if h, missing, err := wireInfraGraphWaveLane(waveLaneBootDeps{
		Getenv: bootEnv(nil),
		APIKey: "key",
	}); err != nil || h != nil || len(missing) != 1 {
		t.Fatalf("nil boot graph = (%v, %v, %v), want missing graph", h, missing, err)
	}

	boom := errors.New("edge boom")

	// graph.open() error refuses boot on both graph-only and aggregate lanes.
	bOpenErr := &boot{}
	varsOpenErr := graphEnv(map[string]string{
		api.InfraRelationshipsComputeEnvVar: "1",
		infraread.DSNEnv:                    infraBootTestDSN,
	})
	gOpenErr := newGraphReadRuntime(bOpenErr, bootEnv(varsOpenErr))
	gOpenErr.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
	if _, _, err := wireInfraGraphWaveLane(waveLaneBootDeps{
		Boot: bOpenErr, Getenv: bootEnv(varsOpenErr), APIKey: "key", Graph: gOpenErr,
	}); !errors.Is(err, boom) {
		t.Fatalf("graph open err = %v, want %v", err, boom)
	}
	if _, _, err := wireInfraAggregateWaveLane(waveLaneBootDeps{
		Boot: &boot{}, Getenv: bootEnv(varsOpenErr), APIKey: "key", Graph: gOpenErr,
	}); !errors.Is(err, boom) {
		t.Fatalf("agg graph open err = %v, want %v", err, boom)
	}

	// buildMux error refuses boot on both graph-only and aggregate lanes,
	// and aggregate telemetry error refuses boot.
	bMuxErr := &boot{}
	t.Cleanup(func() { closePools(bMuxErr.closers(), poolCloseTimeout, nil) })
	varsAll := graphEnv(map[string]string{
		api.InfraResourcesCountComputeEnvVar: "1",
		api.InfraRelationshipsComputeEnvVar:  "1",
		infraread.DSNEnv:                     infraBootTestDSN,
	})
	gAll, _ := findingsFakeGraphRuntime(bMuxErr, bootEnv(varsAll), &fakeGraphFactory{})
	depsMuxErr := waveLaneBootDeps{Boot: bMuxErr, Getenv: bootEnv(varsAll), APIKey: "key", Graph: gAll}
	stubDB := newCorrStubDB(t, 2)
	rt := infraRuntimeFor(depsMuxErr)
	rt.open = func(infraread.Config, infraread.OpenOptions) (*sql.DB, error) { return stubDB, nil }
	rt.probe = func(context.Context, *sql.DB) (infraread.Report, error) {
		return infraread.Report{Verdict: infraread.VerdictCompatible}, nil
	}
	rt.buildMux = func(func(string) string, string, *sql.DB, coreserve.GraphQuery, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
		return nil, boom
	}
	if _, _, err := wireInfraAggregateWaveLane(depsMuxErr); !errors.Is(err, boom) {
		t.Fatalf("agg buildMux err = %v, want %v", err, boom)
	}
	// Second lane on the same boot exercises owned==false in installOwnedInfraTelemetry.
	if _, _, err := wireInfraGraphWaveLane(depsMuxErr); !errors.Is(err, boom) {
		t.Fatalf("graph buildMux err = %v, want %v", err, boom)
	}

	// Aggregate telemetry failure refuses boot.
	bTelErr := &boot{}
	gTel, _ := findingsFakeGraphRuntime(bTelErr, bootEnv(varsAll), &fakeGraphFactory{})
	if _, _, err := wireInfraAggregateWaveLane(waveLaneBootDeps{
		Boot: bTelErr, Getenv: bootEnv(varsAll), APIKey: "key", Graph: gTel,
		buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, boom },
	}); !errors.Is(err, boom) {
		t.Fatalf("agg telemetry err = %v, want %v", err, boom)
	}
}
