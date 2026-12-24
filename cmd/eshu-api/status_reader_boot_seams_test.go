// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Status reader runtime seams (eshu-hq/eshu-api#289): the memoized
// source, the nine-term primary-line budget, the probe policy and
// its closed reasons, the telemetry reuse order, and the boot
// refusals. Mirrors the supply-chain reader suites
// (supplychain_reader_boot_test.go, supplychain_reader_boot_seams_test.go).

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// errStatusSeamBoom is the fixed seam failure the boot-refusal legs feed.
var errStatusSeamBoom = errors.New("status seam refused")

// statusProbeCalls counts probe calls and answers a fixed report.
type statusProbeCalls struct {
	calls  atomic.Int32
	report pgpools.Report
	err    error
}

func (c *statusProbeCalls) probe(context.Context, *sql.DB) (pgpools.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// statusReaderDSN never resolves: the pool never dials at boot.
const statusReaderDSN = "postgres://status_role:pw@127.0.0.1:1/eshu?sslmode=disable"

func statusReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: statusReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestStatusReaderRuntime builds a status-reader runtime over a
// fresh boot with a compatible probe; opens counts the pool opens.
func newTestStatusReaderRuntime(t *testing.T, getenv func(string) string) (*statusReaderRuntime, *boot, *bytes.Buffer, *statusProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newStatusReaderRuntime(b, srv, getenv, log)
	calls := &statusProbeCalls{report: pgpools.Report{Verdict: pgpools.VerdictCompatible}}
	opens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// statusFakePool is a predecessor pool whose only boot-visible trait
// is its per-replica ceiling.
func statusFakePool(t *testing.T, maxConns int) *sql.DB {
	t.Helper()
	db := sql.OpenDB(&emptyRowsDB{})
	db.SetMaxOpenConns(maxConns)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestStatusReaderRuntimeDefaultsNilLog pins the logger default: a
// nil log still wires the production seams and the pool opens.
func TestStatusReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newStatusReaderRuntime(b, srv, statusReaderEnv(nil), nil)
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

func TestStatusReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestStatusReaderRuntime(t, statusReaderEnv(nil))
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

func TestStatusReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, calls, opens := newTestStatusReaderRuntime(t, statusReaderEnv(map[string]string{pgpools.ReadDSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 || len(b.closers()) != 0 || rt.db != nil {
		t.Fatalf("an absent DSN probed %d, opened %d, recorded %v, db %v", calls.calls.Load(), opens.Load(), closerNames(b), rt.db)
	}
}

func TestStatusReaderProbePolicyFailsClosed(t *testing.T) {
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
			rt, b, _, _, _ := newTestStatusReaderRuntime(t, statusReaderEnv(nil))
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

// TestStatusReaderReusesBootTelemetry pins the telemetry order:
// every predecessor lane's providers are reused before the status
// lane builds its own, and reuse records no telemetry closer.
func TestStatusReaderReusesBootTelemetry(t *testing.T) {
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
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestStatusReaderRuntime(t, statusReaderEnv(nil))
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

func TestStatusReaderBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("telemetry", func(t *testing.T) {
		t.Parallel()
		rt, _, _, _, opens := newTestStatusReaderRuntime(t, statusReaderEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errStatusSeamBoom }
		_, _, err := rt.source()
		if !errors.Is(err, errStatusSeamBoom) || !strings.Contains(err.Error(), "otel providers") || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want the wrapped telemetry error before any open", err, opens.Load())
		}
	})
}

func TestStatusLaneReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	for name, tc := range map[string]struct {
		source     statusReaderSource
		wantMiss   string
		wantErr    error
		wantReader bool
	}{
		"nil source":          {nil, "status reader (no source in this build)", nil, false},
		"source returns none": {(&countingStatusSource{}).source, "status reader (source returned none)", nil, false},
		"reader without pool": {(&countingStatusSource{reader: &statusReader{}}).source, "status reader (source returned none)", nil, true},
		"source error":        {(&countingStatusSource{err: errStatusSeamBoom}).source, "", errStatusSeamBoom, false},
		"missing passes":      {(&countingStatusSource{missing: []string{"reader pool (x)"}}).source, "reader pool (x)", nil, false},
		"ready":               {(&countingStatusSource{reader: &statusReader{DB: pool}}).source, "", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reader, missing, err := statusLaneReader(tc.source)
			if !errors.Is(err, tc.wantErr) || (reader != nil) != tc.wantReader {
				t.Fatalf("statusLaneReader = (%v, %v, %v), want reader=%v err=%v", reader, missing, err, tc.wantReader, tc.wantErr)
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

func TestStatusGateGetenv(t *testing.T) {
	t.Parallel()

	blank := statusGateGetenv(nil)
	for _, key := range []string{statusSummaryReadEnv, statusSummaryStaleEnv, "ESHU_API_KEY", ""} {
		if got := blank(key); got != "" {
			t.Fatalf("nil getenv %q = %q, want blank", key, got)
		}
	}
	gated := statusGateGetenv(bootEnv(map[string]string{
		statusSummaryReadEnv: "true", statusSummaryStaleEnv: "2m", "ESHU_API_KEY": "secret",
	}))
	if gated(statusSummaryReadEnv) != "true" || gated(statusSummaryStaleEnv) != "2m" {
		t.Fatal("the two summary gates must pass through")
	}
	if got := gated("ESHU_API_KEY"); got != "" {
		t.Fatalf("ungated key = %q, want blank so no secret reaches the mux", got)
	}
}

// TestApplyStatusComputeChainedSeamLegs pins the chained apply's
// remaining real branches: a nil logger still wires the lane, a
// broken scoped registry refuses through the apply, and degenerate
// sources leave the static list local with one missing-piece line.
func TestApplyStatusComputeChainedSeamLegs(t *testing.T) {
	t.Parallel()

	t.Run("nil log wires", func(t *testing.T) {
		t.Parallel()
		_, hits := countingCore(t)
		srv := api.NewServer("key")
		env := bootEnv(nil)
		if err := applyStatusComputeChained(srv, env, "key", missingStatusSource(t), nil, nil, nil); err != nil {
			t.Fatalf("ON nil log: err = %v, want nil", err)
		}
		if rec := bootServeSupply(srv, "key", "/api/v0/status/ingesters"); rec.Code != http.StatusOK || hits.Load() != 0 {
			t.Errorf("list = %d with %d core hits, want the local 200", rec.Code, hits.Load())
		}
	})

	t.Run("broken scoped registry refuses", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("key")
		env := bootEnv(map[string]string{
			scopedTokensFileEnv: "/nonexistent/scoped-tokens.json",
		})
		err := applyStatusComputeChained(srv, env, "key", missingStatusSource(t), nil, nil, discardLog())
		if err == nil || !strings.Contains(err.Error(), "scoped-token chain") {
			t.Fatalf("err = %v, want a refusal naming the scoped-token chain", err)
		}
	})

	for name, tc := range map[string]struct {
		source statusReaderSource
		want   string
	}{
		"nil source":          {nil, "status reader (no source in this build)"},
		"source returns none": {(&countingStatusSource{}).source, "status reader (source returned none)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, hits := countingCore(t)
			var logBuf bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logBuf, nil))
			srv := api.NewServer("key")
			env := bootEnv(map[string]string{pgpools.ReadDSNEnv: "postgres://status:1/eshu?sslmode=disable"})
			if err := applyStatusComputeChained(srv, env, "key", tc.source, nil, nil, log); err != nil {
				t.Fatalf("ON degenerate source: err = %v, want nil", err)
			}
			if !strings.Contains(logBuf.String(), tc.want) {
				t.Errorf("log = %q, want one line naming %q", logBuf.String(), tc.want)
			}
			if rec := bootServeSupply(srv, "key", "/api/v0/status/ingesters"); rec.Code != http.StatusOK || hits.Load() != 0 {
				t.Errorf("list = %d with %d core hits, want the local 200", rec.Code, hits.Load())
			}
		})
	}
}
