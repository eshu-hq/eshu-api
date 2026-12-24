// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// supplyProbeCalls counts probe calls and answers a fixed report.
type supplyProbeCalls struct {
	calls  atomic.Int32
	report pgpools.Report
	err    error
}

func (c *supplyProbeCalls) probe(context.Context, *sql.DB) (pgpools.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// supplyReaderDSN never resolves: the pool never dials at boot.
const supplyReaderDSN = "postgres://supply_role:pw@127.0.0.1:1/eshu?sslmode=disable"

// supplyReaderEnv is a supply-reader environment with extra overrides.
func supplyReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: supplyReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestSupplyReaderRuntime builds a supply-reader runtime over a fresh
// boot with a compatible probe; opens counts the pool opens.
func newTestSupplyReaderRuntime(t *testing.T, getenv func(string) string) (*supplyChainReaderRuntime, *boot, *bytes.Buffer, *supplyProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newSupplyChainReaderRuntime(b, srv, getenv, log)
	calls := &supplyProbeCalls{report: pgpools.Report{Verdict: pgpools.VerdictCompatible}}
	opens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

func TestSupplyChainReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
	again, _, _ := rt.source()
	if again != reader {
		t.Fatalf("second source = %p (first %p): want one memoized build", again, reader)
	}
	if got := strings.Join(closerNames(b), ","); got != otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
}

func TestSupplyChainReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, calls, opens := newTestSupplyReaderRuntime(t, supplyReaderEnv(map[string]string{pgpools.ReadDSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 || len(b.closers()) != 0 || rt.db != nil {
		t.Fatalf("an absent DSN probed %d, opened %d, recorded %v, db %v", calls.calls.Load(), opens.Load(), closerNames(b), rt.db)
	}
}

// TestSupplyChainReaderFiveTermBoundary pins the joint share with the
func TestSupplyChainReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report pgpools.Report
		err    error
		want   string
	}{
		"incompatible": {pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil, "incompatible (missing: fact_records.payload)"},
		"absent":       {pgpools.Report{Verdict: pgpools.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)"},
		"timeout":      {pgpools.Report{}, context.DeadlineExceeded, "reason=timeout"},
		"failed":       {pgpools.Report{}, errors.New("dial refused"), "reason=failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
			miss := "schema probe for the read role: " + tc.want
			if tc.err != nil {
				miss = "schema probe for the read role: failed (" + tc.want + ")"
			}
			stagedBootPG(b, stagedPGReadUnready(t, []string{miss}))
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
			if rt.db != nil {
				t.Fatal("no pool may be retained on an unready staged boot")
			}
		})
	}
}
