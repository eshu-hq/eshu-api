// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Repositories reader runtime seams (epic eshu-hq/eshu-api#69
// repositories wave L0): the memoized source, the eleven-term
// primary-line budget (this lane opens eleventh, so it validates
// its eleven-term prefix; the findings, package-registry, content, and
// semantic search readers open after it), the probe policy and its closed reasons, the telemetry
// reuse order, and the boot refusals. Mirrors the impact reader suite
// (impact_reader_boot_seams_test.go).

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// errRepositoriesSeamBoom is the fixed seam failure the
// boot-refusal legs feed.
var errRepositoriesSeamBoom = errors.New("repositories seam refused")

// repositoriesProbeCalls counts probe calls and answers a fixed report.
type repositoriesProbeCalls struct {
	calls  atomic.Int32
	report pgpools.Report
	err    error
}

func (c *repositoriesProbeCalls) probe(context.Context, *sql.DB) (pgpools.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// repositoriesReaderDSN never resolves: the pool never dials at boot.
const repositoriesReaderDSN = "postgres://repositories_role:pw@127.0.0.1:1/eshu?sslmode=disable"

func repositoriesReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: repositoriesReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestRepositoriesReaderRuntime builds a repositories-reader
// runtime over a fresh boot with a compatible probe; opens counts
// the pool opens.
func newTestRepositoriesReaderRuntime(t *testing.T, getenv func(string) string) (*repositoriesReaderRuntime, *boot, *bytes.Buffer, *repositoriesProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newRepositoriesReaderRuntime(b, srv, getenv, log)
	calls := &repositoriesProbeCalls{report: pgpools.Report{Verdict: pgpools.VerdictCompatible}}
	opens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// TestRepositoriesReaderRuntimeDefaultsNilLog pins the logger
// default: a nil log still wires the production seams and the pool
// opens.
func TestRepositoriesReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newRepositoriesReaderRuntime(b, srv, repositoriesReaderEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production telemetry seam")
	}
	stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
}

func TestRepositoriesReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(nil))
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
	if reader.Instruments == nil || rt.tel == nil || reader.Instruments != rt.tel.instruments {
		t.Fatal("the reader must hand the mux the lane telemetry's instruments")
	}
	again, _, _ := rt.source()
	if again != reader {
		t.Fatalf("second source = %p (first %p): want one memoized build", again, reader)
	}
	if got := strings.Join(closerNames(b), ","); got != otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
}

// TestRepositoriesReaderSourceConcurrentSingleFlight pins the
// memoized source under concurrent calls: 16 concurrent callers
// share one build — one probe, one open — and every caller gets
// the same reader. The boot calls source once, sequentially; this
// pins the memoization for any future leaf that retains the
// source.
func TestRepositoriesReaderSourceConcurrentSingleFlight(t *testing.T) {
	t.Parallel()

	rt, _, _, _, _ := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(nil))
	const callers = 16
	type outcome struct {
		reader  *repositoriesReader
		missing []string
		err     error
	}
	results := make([]outcome, callers)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			reader, missing, err := rt.source()
			results[i] = outcome{reader, missing, err}
		}(i)
	}
	wg.Wait()
	first := results[0].reader
	if first == nil || first.DB == nil {
		t.Fatalf("first caller = (%v, %v), want the memoized reader with a pool", first, results[0].missing)
	}
	for i, r := range results {
		if r.err != nil || len(r.missing) != 0 || r.reader != first {
			t.Fatalf("caller %d = (%v, %v, %v), want the one memoized reader %p", i, r.reader, r.missing, r.err, first)
		}
	}
}

func TestRepositoriesReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(map[string]string{pgpools.ReadDSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want one missing piece naming the DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 {
		t.Fatalf("probes %d, opens %d: want no probe and no open without a DSN", calls.calls.Load(), opens.Load())
	}
}

func TestRepositoriesReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report pgpools.Report
		err    error
		want   string
		log    string
	}{
		"incompatible": {pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil, "incompatible (missing: fact_records.payload)", `"verdict":"incompatible"`},
		"absent":       {pgpools.Report{Verdict: pgpools.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)", `"verdict":"absent"`},
		"timeout":      {pgpools.Report{}, context.DeadlineExceeded, "reason=timeout", `"reason":"timeout"`},
		"failed":       {pgpools.Report{}, errors.New("dial refused"), "reason=failed", `"reason":"failed"`},
		"connect":      {pgpools.Report{}, fmt.Errorf("probe: %w", reasonErr{"not_primary"}), "reason=connect_not_primary", `"reason":"connect_not_primary"`},
		"canceled":     {pgpools.Report{}, context.Canceled, "reason=canceled", `"reason":"canceled"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(nil))
			miss := "schema probe for the read role: " + tc.want
			if tc.err != nil {
				miss = "schema probe for the read role: failed (" + tc.want + ")"
			}
			stagedBootPG(b, stagedPGReadUnready(t, []string{miss}))
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
		})
	}
}

// TestRepositoriesReaderReusesBootTelemetry pins the telemetry
// order: every predecessor lane's providers are reused before the
// repositories lane builds its own, and reuse records no
// telemetry closer.
func TestRepositoriesReaderReusesBootTelemetry(t *testing.T) {
	t.Parallel()

	for name, attach := range map[string]func(*boot, *telemetry){
		"auth library":     func(b *boot, tel *telemetry) { b.libraryAuth = &libraryAuth{telemetry: tel} },
		"mutation writer":  func(b *boot, tel *telemetry) { b.adminMutation = &adminMutationRuntime{tel: tel} },
		"collector reader": func(b *boot, tel *telemetry) { b.collectorFailureReader = &collectorFailureReaderRuntime{tel: tel} },
		"supply reader":    func(b *boot, tel *telemetry) { b.supplyChainReader = &supplyChainReaderRuntime{tel: tel} },
		"suppression writer": func(b *boot, tel *telemetry) {
			b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{tel: tel}
		},
		"code-flow reader": func(b *boot, tel *telemetry) { b.codeFlowReader = &codeFlowReaderRuntime{tel: tel} },
		"code stores":      func(b *boot, tel *telemetry) { b.codeStores = &codeStoresRuntime{tel: tel} },
		"status reader":    func(b *boot, tel *telemetry) { b.statusReader = &statusReaderRuntime{tel: tel} },
		"impact reader":    func(b *boot, tel *telemetry) { b.impactReader = &impactReaderRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(nil))
			tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { tel.shutdown(context.Background()) })
			attach(b, tel)
			built := false
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
				built = true
				return nil, errors.New("must not build owned telemetry on reuse")
			}
			reader, missing, err := rt.source()
			if err != nil || reader == nil || len(missing) != 0 || built || rt.tel != tel {
				t.Fatalf("source = (%v, %v, %v), built %v: want reuse of the attached telemetry", reader, missing, err, built)
			}
			for _, c := range b.pools {
				if c.name == otelProvidersCloser {
					t.Fatal("reused telemetry must not record its own closer")
				}
			}
		})
	}
}

func TestRepositoriesReaderBootRefusals(t *testing.T) {
	t.Parallel()
	t.Run("otel failure refuses", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errRepositoriesSeamBoom
		}
		if _, _, err := rt.source(); !errors.Is(err, errRepositoriesSeamBoom) {
			t.Fatalf("err = %v, want the telemetry refusal", err)
		}
	})
}

func TestRepositoriesLaneReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	for name, tc := range map[string]struct {
		source     repositoriesReaderSource
		wantMiss   string
		wantErr    error
		wantReader bool
	}{
		"nil source":          {nil, "repositories reader (no source in this build)", nil, false},
		"source returns none": {(&countingRepositoriesSource{}).source, "repositories reader (source returned none)", nil, false},
		"reader without pool": {(&countingRepositoriesSource{reader: &repositoriesReader{}}).source, "repositories reader (source returned none)", nil, true},
		"source error":        {(&countingRepositoriesSource{err: errRepositoriesSeamBoom}).source, "", errRepositoriesSeamBoom, false},
		"missing passes":      {(&countingRepositoriesSource{missing: []string{"reader pool (ESHU_API_REPOSITORIES_READ_DSN)"}}).source, "reader pool (ESHU_API_REPOSITORIES_READ_DSN)", nil, false},
		"ready":               {(&countingRepositoriesSource{reader: &repositoriesReader{DB: pool}}).source, "", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reader, missing, err := repositoriesLaneReader(tc.source)
			if !errors.Is(err, tc.wantErr) || (reader != nil) != tc.wantReader {
				t.Fatalf("repositoriesLaneReader = (%v, %v, %v), want reader=%v err=%v", reader, missing, err, tc.wantReader, tc.wantErr)
			}
			if tc.wantMiss == "" && len(missing) != 0 {
				t.Fatalf("missing = %v, want none", missing)
			}
			if tc.wantMiss != "" && (len(missing) != 1 || missing[0] != tc.wantMiss) {
				t.Fatalf("missing = %v, want [%q]", missing, tc.wantMiss)
			}
		})
	}
}

// countingRepositoriesSource is the seam-counting fake for the
// repositories lane reader source.
type countingRepositoriesSource struct {
	reader  *repositoriesReader
	missing []string
	err     error
}

func (c *countingRepositoriesSource) source() (*repositoriesReader, []string, error) {
	if c.err != nil {
		return nil, nil, c.err
	}
	if len(c.missing) > 0 {
		return nil, c.missing, nil
	}
	return c.reader, nil, nil
}
