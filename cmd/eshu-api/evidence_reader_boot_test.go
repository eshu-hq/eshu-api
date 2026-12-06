// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/evidenceread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const evidenceBootTestDSN = "postgres://evuser:evsecret@evhost.invalid:5432/evdb?sslmode=disable"

func TestEvidenceReaderBootSharesOnePoolPerBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	var openCalls, probeCalls atomic.Int32
	stubDB := newCorrStubDB(t, 2)
	log, buf := bootLog()
	deps := waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: bootEnv(map[string]string{evidenceread.DSNEnv: evidenceBootTestDSN}),
		Log:    log,
	}

	rt := evidenceRuntimeFor(deps)
	rt.open = func(cfg evidenceread.Config, opts evidenceread.OpenOptions) (*sql.DB, error) {
		openCalls.Add(1)
		if cfg.MaxConns() != evidenceread.DefaultMaxConns {
			t.Errorf("MaxConns = %d, want %d", cfg.MaxConns(), evidenceread.DefaultMaxConns)
		}
		if opts.Connector == nil || opts.OnConnectFailure == nil {
			t.Error("expected Connector and OnConnectFailure hooks")
		} else {
			_ = opts.Connector(corrStubConnector{})
		}
		return stubDB, nil
	}
	rt.probe = func(context.Context, *sql.DB) (evidenceread.Report, error) {
		probeCalls.Add(1)
		return evidenceread.Report{Verdict: evidenceread.VerdictCompatible}, nil
	}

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
	if openCalls.Load() != 1 || probeCalls.Load() != 1 {
		t.Fatalf("open=%d probe=%d, want 1/1", openCalls.Load(), probeCalls.Load())
	}
	if got := countClosersNamed(b, evidenceReadPoolCloser); got != 1 {
		t.Fatalf("evidence_read_pool closers = %d, want 1", got)
	}
	if len(b.wavePrimaryPools) != 1 || b.wavePrimaryPools[0].name != evidenceProbeRole || b.wavePrimaryPools[0].conns != 2 {
		t.Fatalf("wavePrimaryPools = %+v, want [{evidence reader 2}]", b.wavePrimaryPools)
	}
	if !strings.Contains(buf.String(), `"msg":"evidence reader pool configured"`) ||
		!strings.Contains(buf.String(), `"msg":"evidence schema probe passed"`) {
		t.Errorf("logs = %s, want pool configured and probe passed", buf.String())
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
		if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], evidenceread.DSNEnv) {
			t.Fatalf("unset DSN = (%v, %v, %v), want missing %s", r, missing, err, evidenceread.DSNEnv)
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

	t.Run("invalid DSN refuses boot without leaking secret", func(t *testing.T) {
		t.Parallel()
		_, _, err := evidenceReaderFor(waveLaneBootDeps{
			Boot:   &boot{},
			Getenv: bootEnv(map[string]string{evidenceread.DSNEnv: "postgres://evuser:evsecret@evhost.invalid:notaport/evdb"}),
		})
		if err == nil || strings.Contains(err.Error(), "evsecret") || !strings.Contains(err.Error(), evidenceread.DSNEnv) {
			t.Fatalf("invalid DSN err = %v, want redacted refusal naming %s", err, evidenceread.DSNEnv)
		}
	})

	t.Run("primary-line overflow refuses before opening pool", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			wavePrimaryPools: []primaryLineTerm{{name: "manifest reader", conns: poolbudget.PrimaryPerReplicaShare()}},
		}
		deps := waveLaneBootDeps{
			Boot:   b,
			Getenv: bootEnv(map[string]string{evidenceread.DSNEnv: evidenceBootTestDSN}),
		}
		var opened atomic.Int32
		rt := evidenceRuntimeFor(deps)
		rt.open = func(evidenceread.Config, evidenceread.OpenOptions) (*sql.DB, error) {
			opened.Add(1)
			return nil, nil
		}
		_, _, err := evidenceReaderFor(deps)
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") || opened.Load() != 0 {
			t.Fatalf("overflow = (%v, opened=%d), want budget refusal with 0 opens", err, opened.Load())
		}
	})

	t.Run("telemetry build error refuses boot", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("otel init failed")
		deps := waveLaneBootDeps{
			Boot:   &boot{},
			Getenv: bootEnv(map[string]string{evidenceread.DSNEnv: evidenceBootTestDSN}),
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				return nil, boom
			},
		}
		_, _, err := evidenceReaderFor(deps)
		if !errors.Is(err, boom) {
			t.Fatalf("telemetry err = %v, want %v", err, boom)
		}
	})

	t.Run("open error refuses boot", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		boom := errors.New("connector hook nil")
		deps := waveLaneBootDeps{
			Boot:   b,
			Getenv: bootEnv(map[string]string{evidenceread.DSNEnv: evidenceBootTestDSN}),
		}
		rt := evidenceRuntimeFor(deps)
		rt.open = func(evidenceread.Config, evidenceread.OpenOptions) (*sql.DB, error) {
			return nil, boom
		}
		_, _, err := evidenceReaderFor(deps)
		if !errors.Is(err, boom) {
			t.Fatalf("open err = %v, want %v", err, boom)
		}
	})

	t.Run("probe failure, absent, and incompatible return missing without refusing boot", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			report  evidenceread.Report
			err     error
			wantSub string
		}{
			{"probe_err", evidenceread.Report{}, errors.New("dial tcp refused"), "failed (reason="},
			{"absent", evidenceread.Report{Verdict: evidenceread.VerdictAbsent, Missing: []string{"table admission_decisions"}}, nil, "absent (missing: table admission_decisions)"},
			{"incompatible", evidenceread.Report{Verdict: evidenceread.VerdictIncompatible, Missing: []string{"schema public"}}, nil, "incompatible (missing: schema public)"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				b := &boot{}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				log, buf := bootLog()
				deps := waveLaneBootDeps{
					Boot:   b,
					Getenv: bootEnv(map[string]string{evidenceread.DSNEnv: evidenceBootTestDSN}),
					Log:    log,
				}
				stubDB := newCorrStubDB(t, 2)
				rt := evidenceRuntimeFor(deps)
				rt.open = func(evidenceread.Config, evidenceread.OpenOptions) (*sql.DB, error) {
					return stubDB, nil
				}
				rt.probe = func(context.Context, *sql.DB) (evidenceread.Report, error) {
					return tc.report, tc.err
				}
				r, missing, err := evidenceReaderFor(deps)
				if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.wantSub) {
					t.Fatalf("%s = (%v, %v, %v), want missing containing %q", tc.name, r, missing, err, tc.wantSub)
				}
				if !strings.Contains(buf.String(), `"level":"WARN"`) {
					t.Errorf("%s logs = %s, want WARN", tc.name, buf.String())
				}
			})
		}
	})

	t.Run("no waveLaneWirers registered for evidence or investigations in Wave 1", func(t *testing.T) {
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
			if waveLaneWirers[lane] != nil {
				t.Errorf("waveLaneWirers[%s] must stay nil in Wave 1", lane)
			}
		}
	})
}
