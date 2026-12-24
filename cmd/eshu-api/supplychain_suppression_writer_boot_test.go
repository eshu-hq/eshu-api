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

// suppressionProbeCalls counts probe calls and answers a fixed report.
type suppressionProbeCalls struct {
	calls  atomic.Int32
	report pgpools.Report
	err    error
}

func (c *suppressionProbeCalls) probe(context.Context, *sql.DB) (pgpools.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// suppressionWriterDSN never resolves: the pool never dials at boot.
const suppressionWriterDSN = "postgres://supply_write_role:pw@127.0.0.1:1/eshu?sslmode=disable"

// suppressionWriterEnv is a suppression-writer environment with
// extra overrides.
func suppressionWriterEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.AdminWriteDSNEnv: suppressionWriterDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestSuppressionWriterRuntime builds a suppression-writer
// runtime over a fresh boot with a compatible probe; opens counts
// the pool opens.
func newTestSuppressionWriterRuntime(t *testing.T, getenv func(string) string) (*supplyChainSuppressionWriterRuntime, *boot, *bytes.Buffer, *suppressionProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newSupplyChainSuppressionWriterRuntime(b, srv, getenv, log)
	calls := &suppressionProbeCalls{report: pgpools.Report{Verdict: pgpools.VerdictCompatible}}
	opens := &atomic.Int32{}
	if getenv(pgpools.AdminWriteDSNEnv) != "" {
		stagedBootPG(b, stagedPGWrite(nil, stagedDB(t, 2), nil))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// fakePoolDemand installs a fake opened pool with ceiling n on a
// sibling runtime slot, the shape the joint checks read demand
// from.
func fakePoolDemand(t *testing.T, n int) *sql.DB {
	t.Helper()
	db := sql.OpenDB(&emptyRowsDB{})
	db.SetMaxOpenConns(n)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestSupplyChainSuppressionWriterSourceWiresThePool pins the ON
// build with the read flag nowhere in sight: one memoized pool
// open and probe, lane-owned telemetry acquired on its own (the
// read-flag-OFF acquisition leg), metrics published under the
// writer pool name.
func TestSupplyChainSuppressionWriterSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(nil))
	writer, missing, err := rt.source()
	if err != nil || len(missing) != 0 || writer == nil || writer.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a writer with a pool", writer, missing, err)
	}
	again, _, _ := rt.source()
	if again != writer {
		t.Fatalf("second source = %p (first %p): want one memoized build", again, writer)
	}
	if got := strings.Join(closerNames(b), ","); got != otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
}

func TestSupplyChainSuppressionWriterSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, calls, opens := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(map[string]string{pgpools.AdminWriteDSNEnv: ""}))
	writer, missing, err := rt.source()
	if err != nil || writer != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.AdminWriteDSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN", writer, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 || len(b.closers()) != 0 || rt.db != nil {
		t.Fatalf("an absent DSN probed %d, opened %d, recorded %v, db %v", calls.calls.Load(), opens.Load(), closerNames(b), rt.db)
	}
}

func TestSupplyChainSuppressionWriterProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report pgpools.Report
		err    error
		want   string
	}{
		"incompatible": {pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"fact_records.payload UPDATE"}}, nil, "incompatible (missing: fact_records.payload UPDATE)"},
		"absent":       {pgpools.Report{Verdict: pgpools.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)"},
		"timeout":      {pgpools.Report{}, context.DeadlineExceeded, "reason=timeout"},
		"failed":       {pgpools.Report{}, errors.New("dial refused"), "reason=failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, _ := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(nil))
			miss := "schema probe for the admin_write role: " + tc.want
			if tc.err != nil {
				miss = "schema probe for the admin_write role: failed (" + tc.want + ")"
			}
			stagedBootPG(b, &pgPoolsBoot{adminDB: stagedDB(t, 2), adminMiss: []string{miss}})
			writer, missing, err := rt.source()
			if err != nil || writer != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", writer, missing, err, tc.want)
			}
			if rt.db != nil {
				t.Fatal("no pool may be retained on an unready staged boot")
			}
		})
	}
}
