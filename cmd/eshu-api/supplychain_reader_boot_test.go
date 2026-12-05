// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// supplyProbeCalls counts probe calls and answers a fixed report.
type supplyProbeCalls struct {
	calls  atomic.Int32
	report supplyread.Report
	err    error
}

func (c *supplyProbeCalls) probe(context.Context, *sql.DB) (supplyread.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// supplyReaderDSN never resolves: the pool never dials at boot.
const supplyReaderDSN = "postgres://supply_role:pw@127.0.0.1:1/eshu?sslmode=disable"

// supplyReaderEnv is a supply-reader environment with extra overrides.
func supplyReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{supplyread.DSNEnv: supplyReaderDSN}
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
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newSupplyChainReaderRuntime(b, srv, getenv, log)
	calls := &supplyProbeCalls{report: supplyread.Report{Verdict: supplyread.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg supplyread.Config, opts supplyread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

func TestSupplyChainReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
	again, _, _ := rt.source()
	if again != reader || calls.calls.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("second source = %p (first %p), probes %d, opens %d: want one memoized build", again, reader, calls.calls.Load(), opens.Load())
	}
	if got := strings.Join(closerNames(b), ","); got != supplyChainReadPoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"supply-chain reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"role":"supply-chain reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_db_pool_max_open_connections{|pool="supply_chain_read"`:                        2,
		`eshu_api_db_pool_connect_failures_total{|pool="supply_chain_read",reason="not_primary"`: 0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Fatalf("GET /metrics %s%s = %d, want %d", name, label, got, want)
		}
	}
}

func TestSupplyChainReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, calls, opens := newTestSupplyReaderRuntime(t, supplyReaderEnv(map[string]string{supplyread.DSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], supplyread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 || len(b.closers()) != 0 || rt.db != nil {
		t.Fatalf("an absent DSN probed %d, opened %d, recorded %v, db %v", calls.calls.Load(), opens.Load(), closerNames(b), rt.db)
	}
}

func TestSupplyChainReaderSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env       map[string]string
		writer    int
		delta     int
		collector int
		want      string
	}{
		"max without dsn":   {map[string]string{supplyread.DSNEnv: "", supplyread.MaxConnsEnv: "4"}, 0, 0, 0, supplyread.MaxConnsEnv},
		"reader over share": {map[string]string{supplyread.MaxConnsEnv: "125"}, 0, 0, 0, "auth 0 + adminwrite 0 + delta-union reader 0 + collector-failure reader 0 + supply-chain reader 125"},
		"joint over share":  {map[string]string{supplyread.MaxConnsEnv: "11"}, 110, 0, 4, "auth 0 + adminwrite 110 + delta-union reader 0 + collector-failure reader 4 + supply-chain reader 11"},
		// The delta-union reader demand joins the sum: 110 + 4 + 10 passed
		// at four terms (124) and now refuses at five (127).
		"delta tips the sum": {map[string]string{supplyread.MaxConnsEnv: "10"}, 110, 3, 4, "auth 0 + adminwrite 110 + delta-union reader 3 + collector-failure reader 4 + supply-chain reader 10"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, opens := newTestSupplyReaderRuntime(t, supplyReaderEnv(tc.env))
			if tc.writer > 0 {
				b.adminMutation = &adminMutationRuntime{perReplicaConns: tc.writer}
			}
			b.deltaUnionPerReplicaConns = tc.delta
			if tc.collector > 0 {
				db := sql.OpenDB(&emptyRowsDB{})
				db.SetMaxOpenConns(tc.collector)
				t.Cleanup(func() { _ = db.Close() })
				b.collectorFailureReader = &collectorFailureReaderRuntime{db: db}
			}
			_, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

// TestSupplyChainReaderFiveTermBoundary pins the joint share with the
// delta-union reader open: 115 + 3 + 2 + 4 = 124 still wires the pool,
// one more connection refuses (covered in the refusals above).
func TestSupplyChainReaderFiveTermBoundary(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(map[string]string{supplyread.MaxConnsEnv: "4"}))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 115}
	b.deltaUnionPerReplicaConns = 3
	db := sql.OpenDB(&emptyRowsDB{})
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	b.collectorFailureReader = &collectorFailureReaderRuntime{db: db}
	if reader, missing, err := rt.source(); err != nil || reader == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want 115 + 3 + 2 + 4 = 124 to pass", reader, missing, err)
	}
}

func TestSupplyChainReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report supplyread.Report
		err    error
		want   string
	}{
		"incompatible": {supplyread.Report{Verdict: supplyread.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil, "incompatible (missing: fact_records.payload)"},
		"absent":       {supplyread.Report{Verdict: supplyread.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)"},
		"timeout":      {supplyread.Report{}, context.DeadlineExceeded, "reason=timeout"},
		"failed":       {supplyread.Report{}, errors.New("dial refused"), "reason=failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, _, _, _, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
			rt.probe = (&supplyProbeCalls{report: tc.report, err: tc.err}).probe
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
			if rt.db == nil {
				t.Fatal("the pool must still open and record its closer on a failed probe")
			}
		})
	}
}
