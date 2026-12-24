// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
)

const evidenceBootTestDSN = "postgres://evuser:evsecret@evhost.invalid:5432/evdb?sslmode=disable"

func TestEvidenceReaderBootSharesOnePoolPerBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	stubDB := newCorrStubDB(t, 2)
	log, _ := bootLog()
	deps := waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: bootEnv(map[string]string{pgpools.ReadDSNEnv: evidenceBootTestDSN}),
		Log:    log,
	}

	stagedBootPG(b, stagedPGRead(stubDB))
	_ = evidenceRuntimeFor(deps)

	// Simulate concurrent Wave 2B (evidence) and Wave 2D (deployable-unit) callers.
	var wg sync.WaitGroup
	readers := make([]*evidenceReader, 4)
	for i := range readers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r, missing, err := evidenceReaderFor(deps)
			if err != nil || len(missing) != 0 || r == nil || r.DB != stubDB || r.Instruments == nil {
				t.Errorf("caller %d = (%v, %v, %v), want ready reader", idx, r, missing, err)
			}
			readers[idx] = r
		}(i)
	}
	wg.Wait()

	for i := 1; i < len(readers); i++ {
		if readers[i] != readers[0] {
			t.Fatalf("caller %d got distinct reader %p, want shared %p", i, readers[i], readers[0])
		}
	}
	if got := countClosersNamed(b, otelProvidersCloser); got != 1 {
		t.Fatalf("otel_providers closers = %d, want 1", got)
	}
}

func TestEvidenceReaderBootMissingAndErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("unset DSN returns missing without opening or reserving", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		r, missing, err := evidenceReaderFor(waveLaneBootDeps{
			Boot:   b,
			Getenv: bootEnv(nil),
		})
		if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
			t.Fatalf("unset DSN = (%v, %v, %v), want missing %s", r, missing, err, pgpools.ReadDSNEnv)
		}
		if len(b.wavePrimaryPools) != 0 || len(b.pools) != 0 {
			t.Fatalf("unset DSN mutated boot: wavePrimaryPools=%d pools=%d", len(b.wavePrimaryPools), len(b.pools))
		}
	})

	t.Run("nil boot constructs uncached runtime cleanly", func(t *testing.T) {
		t.Parallel()
		r, missing, err := evidenceReaderFor(waveLaneBootDeps{
			Getenv: bootEnv(nil),
		})
		if err != nil || r != nil || len(missing) != 1 {
			t.Fatalf("nil boot unset = (%v, %v, %v), want missing", r, missing, err)
		}
	})
	t.Run("telemetry build error refuses boot", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("otel init failed")
		deps := waveLaneBootDeps{
			Boot:   stagedBootPG(&boot{}, stagedPGRead(stagedDB(t, 2))),
			Getenv: bootEnv(map[string]string{pgpools.ReadDSNEnv: evidenceBootTestDSN}),
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, boom
			},
		}
		_, _, err := evidenceReaderFor(deps)
		if !errors.Is(err, boom) {
			t.Fatalf("telemetry err = %v, want %v", err, boom)
		}
	})
	t.Run("probe failure, absent, and incompatible return missing without refusing boot", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			report  pgpools.Report
			err     error
			wantSub string
		}{
			{"probe_err", pgpools.Report{}, errors.New("dial tcp refused"), "failed (reason="},
			{"absent", pgpools.Report{Verdict: pgpools.VerdictAbsent, Missing: []string{"table admission_decisions"}}, nil, "absent (missing: table admission_decisions)"},
			{"incompatible", pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"schema public"}}, nil, "incompatible (missing: schema public)"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				log, _ := bootLog()
				deps := waveLaneBootDeps{
					Boot:   b,
					Getenv: bootEnv(map[string]string{pgpools.ReadDSNEnv: evidenceBootTestDSN}),
					Log:    log,
				}
				stubDB := newCorrStubDB(t, 2)
				_ = evidenceRuntimeFor(deps)
				stagedBootPG(b, &pgPoolsBoot{readDB: stubDB, readMiss: []string{"schema probe for the read role: " + tc.wantSub}})
				r, missing, err := evidenceReaderFor(deps)
				if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.wantSub) {
					t.Fatalf("%s = (%v, %v, %v), want missing containing %q", tc.name, r, missing, err, tc.wantSub)
				}
			})
		}
	})

	t.Run("all 16 Goal #69 Wave 2 lanes register waveLaneWirers", func(t *testing.T) {
		t.Parallel()
		for _, lane := range []api.WaveComputeLane{
			api.WaveLaneCloudInventory,
			api.WaveLaneCloudResources,
			api.WaveLaneCloudSSMHostInventory,
			api.WaveLaneCloudRuntimeDrift,
			api.WaveLaneEvidenceAdmissionDecisions,
			api.WaveLaneEvidenceBundle,
			api.WaveLaneEvidenceRelationships,
			api.WaveLaneEvidenceCitations,
			api.WaveLaneInfraResourcesCount,
			api.WaveLaneInfraResourcesInventory,
			api.WaveLaneInfraRelationships,
			api.WaveLaneInfraResourcesSearch,
			api.WaveLaneInvestigationsDeployableUnit,
			api.WaveLaneInvestigationsDrift,
			api.WaveLaneInvestigationsServices,
			api.WaveLaneInvestigationsSupplyChainImpact,
		} {
			if waveLaneWirers[lane] == nil {
				t.Errorf("waveLaneWirers[%s] must be registered", lane)
			}
		}
	})
}
