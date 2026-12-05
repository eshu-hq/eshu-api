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
	"github.com/eshu-hq/eshu-api/internal/supplywrite"
)

// suppressionProbeCalls counts probe calls and answers a fixed report.
type suppressionProbeCalls struct {
	calls  atomic.Int32
	report supplywrite.Report
	err    error
}

func (c *suppressionProbeCalls) probe(context.Context, *sql.DB) (supplywrite.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// suppressionWriterDSN never resolves: the pool never dials at boot.
const suppressionWriterDSN = "postgres://supply_write_role:pw@127.0.0.1:1/eshu?sslmode=disable"

// suppressionWriterEnv is a suppression-writer environment with
// extra overrides.
func suppressionWriterEnv(extra map[string]string) func(string) string {
	vars := map[string]string{supplywrite.DSNEnv: suppressionWriterDSN}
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
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newSupplyChainSuppressionWriterRuntime(b, srv, getenv, log)
	calls := &suppressionProbeCalls{report: supplywrite.Report{Verdict: supplywrite.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg supplywrite.Config, opts supplywrite.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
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

// TestCodeFlowFullSumIncludesSuppressionWriter pins the seventh
// term at the code-flow reader's joint check (the pattern
// extended exactly): adminwrite 120 + the opened suppression
// writer pool's 2 + the code-flow pool's 2 = 124 wires the lane,
// while one more writer connection — the identical demand with
// the writer at 3 — refuses the boot naming the writer term.
func TestCodeFlowFullSumIncludesSuppressionWriter(t *testing.T) {
	t.Parallel()

	rt, b, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 120}
	b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{db: fakePoolDemand(t, 3)}
	_, _, err := rt.source()
	want := "auth 0 + adminwrite 120 + delta-union reader 0 + collector-failure reader 0 + supply-chain reader 0 + supply-chain suppression writer 3 + code-flow reader 2"
	if err == nil || !strings.Contains(err.Error(), want) || opens.Load() != 0 {
		t.Fatalf("source err = %v (opens %d), want the joint budget refusal naming %q before any open", err, opens.Load(), want)
	}

	// Control: the identical demand with the writer at 2
	// (120 + 2 + 2 = 124 of 124) wires the lane, proving the writer
	// term is summed, not ignored.
	rt2, b2, _, _, opens2 := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
	b2.adminMutation = &adminMutationRuntime{perReplicaConns: 120}
	b2.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{db: fakePoolDemand(t, 2)}
	handler, missing, err := rt2.source()
	if err != nil || len(missing) != 0 || handler == nil || opens2.Load() != 1 {
		t.Fatalf("control source = (%v, %v, %v) opens %d, want 120 + 2 + 2 = 124 to wire the lane", handler, missing, err, opens2.Load())
	}
}

// TestSupplyChainSuppressionWriterSourceWiresThePool pins the ON
// build with the read flag nowhere in sight: one memoized pool
// open and probe, lane-owned telemetry acquired on its own (the
// read-flag-OFF acquisition leg), metrics published under the
// writer pool name.
func TestSupplyChainSuppressionWriterSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(nil))
	writer, missing, err := rt.source()
	if err != nil || len(missing) != 0 || writer == nil || writer.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a writer with a pool", writer, missing, err)
	}
	again, _, _ := rt.source()
	if again != writer || calls.calls.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("second source = %p (first %p), probes %d, opens %d: want one memoized build", again, writer, calls.calls.Load(), opens.Load())
	}
	if got := strings.Join(closerNames(b), ","); got != supplyChainSuppressionWritePoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"supply-chain suppression writer pool configured","per_replica_conns":2,"primary_line_total":`,
		`"role":"supply-chain suppression writer","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_db_pool_max_open_connections{|pool="supply_chain_suppression_write"`:                        2,
		`eshu_api_db_pool_connect_failures_total{|pool="supply_chain_suppression_write",reason="not_primary"`: 0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Fatalf("GET /metrics %s%s = %d, want %d", name, label, got, want)
		}
	}
}

func TestSupplyChainSuppressionWriterSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, calls, opens := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(map[string]string{supplywrite.DSNEnv: ""}))
	writer, missing, err := rt.source()
	if err != nil || writer != nil || len(missing) != 1 || !strings.Contains(missing[0], supplywrite.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN", writer, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 || len(b.closers()) != 0 || rt.db != nil {
		t.Fatalf("an absent DSN probed %d, opened %d, recorded %v, db %v", calls.calls.Load(), opens.Load(), closerNames(b), rt.db)
	}
}

func TestSupplyChainSuppressionWriterSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env       map[string]string
		writer    int
		collector int
		supply    int
		want      string
	}{
		"max without dsn":   {map[string]string{supplywrite.DSNEnv: "", supplywrite.MaxConnsEnv: "4"}, 0, 0, 0, supplywrite.MaxConnsEnv},
		"writer over share": {map[string]string{supplywrite.MaxConnsEnv: "125"}, 0, 0, 0, "auth 0 + adminwrite 0 + delta-union reader 0 + collector-failure reader 0 + supply-chain reader 0 + supply-chain suppression writer 125"},
		"joint over share":  {map[string]string{supplywrite.MaxConnsEnv: "10"}, 111, 4, 0, "auth 0 + adminwrite 111 + delta-union reader 0 + collector-failure reader 4 + supply-chain reader 0 + supply-chain suppression writer 10"},
		// The supply-chain reader demand joins the sum: 111 + 4 + 2 + 8
		// passed without the reader term (123) and refuses with it (125).
		"reader tips the sum": {map[string]string{supplywrite.MaxConnsEnv: "8"}, 111, 4, 2, "auth 0 + adminwrite 111 + delta-union reader 0 + collector-failure reader 4 + supply-chain reader 2 + supply-chain suppression writer 8"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, opens := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(tc.env))
			if tc.writer > 0 {
				b.adminMutation = &adminMutationRuntime{perReplicaConns: tc.writer}
			}
			if tc.collector > 0 {
				b.collectorFailureReader = &collectorFailureReaderRuntime{db: fakePoolDemand(t, tc.collector)}
			}
			if tc.supply > 0 {
				b.supplyChainReader = &supplyChainReaderRuntime{db: fakePoolDemand(t, tc.supply)}
			}
			_, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

// TestSupplyChainSuppressionWriterSixTermBoundary pins the joint
// share at the writer's prefix: 111 + 3 + 2 + 2 + 6 = 124 still wires
// the pool, one more connection refuses (covered in the refusals
// above).
func TestSupplyChainSuppressionWriterSixTermBoundary(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(map[string]string{supplywrite.MaxConnsEnv: "6"}))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 111}
	b.deltaUnionPerReplicaConns = 3
	b.collectorFailureReader = &collectorFailureReaderRuntime{db: fakePoolDemand(t, 2)}
	b.supplyChainReader = &supplyChainReaderRuntime{db: fakePoolDemand(t, 2)}
	if writer, missing, err := rt.source(); err != nil || writer == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want 111 + 3 + 2 + 2 + 6 = 124 to pass", writer, missing, err)
	}
}

func TestSupplyChainSuppressionWriterProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report supplywrite.Report
		err    error
		want   string
	}{
		"incompatible": {supplywrite.Report{Verdict: supplywrite.VerdictIncompatible, Missing: []string{"fact_records.payload UPDATE"}}, nil, "incompatible (missing: fact_records.payload UPDATE)"},
		"absent":       {supplywrite.Report{Verdict: supplywrite.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)"},
		"timeout":      {supplywrite.Report{}, context.DeadlineExceeded, "reason=timeout"},
		"failed":       {supplywrite.Report{}, errors.New("dial refused"), "reason=failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, _, _, _, _ := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(nil))
			rt.probe = (&suppressionProbeCalls{report: tc.report, err: tc.err}).probe
			writer, missing, err := rt.source()
			if err != nil || writer != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", writer, missing, err, tc.want)
			}
			if rt.db == nil {
				t.Fatal("the pool must still open and record its closer on a failed probe")
			}
		})
	}
}
