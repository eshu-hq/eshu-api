// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Repositories reader runtime seams (epic eshu-hq/eshu-api#69
// repositories wave L0): the memoized source, the eleven-term
// primary-line budget (this lane is the eleventh term and validates
// its eleven-term prefix; the findings reader opens after it as the
// twelfth term and the package-registry reader as the thirteenth and
// final full-sum validator), the probe policy and its closed reasons,
// the telemetry reuse order, and the boot refusals. Mirrors the
// impact reader suite (impact_reader_boot_seams_test.go).

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/repositoriesread"
)

// errRepositoriesSeamBoom is the fixed seam failure the
// boot-refusal legs feed.
var errRepositoriesSeamBoom = errors.New("repositories seam refused")

// repositoriesProbeCalls counts probe calls and answers a fixed report.
type repositoriesProbeCalls struct {
	calls  atomic.Int32
	report repositoriesread.Report
	err    error
}

func (c *repositoriesProbeCalls) probe(context.Context, *sql.DB) (repositoriesread.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// repositoriesReaderDSN never resolves: the pool never dials at boot.
const repositoriesReaderDSN = "postgres://repositories_role:pw@127.0.0.1:1/eshu?sslmode=disable"

func repositoriesReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{repositoriesread.DSNEnv: repositoriesReaderDSN}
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
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newRepositoriesReaderRuntime(b, srv, getenv, log)
	calls := &repositoriesProbeCalls{report: repositoriesread.Report{Verdict: repositoriesread.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg repositoriesread.Config, opts repositoriesread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// TestRepositoriesReaderRuntimeDefaultsNilLog pins the logger
// default: a nil log still wires the production seams and the pool
// opens.
func TestRepositoriesReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newRepositoriesReaderRuntime(b, srv, repositoriesReaderEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.probe == nil || rt.open == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production probe, open, and telemetry seams")
	}
	rt.probe = (&repositoriesProbeCalls{report: repositoriesread.Report{Verdict: repositoriesread.VerdictCompatible}}).probe
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
}

func TestRepositoriesReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(nil))
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
	if reader.Instruments == nil || rt.tel == nil || reader.Instruments != rt.tel.instruments {
		t.Fatal("the reader must hand the mux the lane telemetry's instruments")
	}
	again, _, _ := rt.source()
	if again != reader || calls.calls.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("second source = %p (first %p), probes %d, opens %d: want one memoized build", again, reader, calls.calls.Load(), opens.Load())
	}
	if got := strings.Join(closerNames(b), ","); got != repositoriesReadPoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"repositories reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"msg":"repositories schema probe passed"`,
		`"role":"repositories reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_db_pool_max_open_connections{|pool="repositories_read"`:                        2,
		`eshu_api_db_pool_connect_failures_total{|pool="repositories_read",reason="not_primary"`: 0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Fatalf("GET /metrics %s%s = %d, want %d", name, label, got, want)
		}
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

	rt, _, _, calls, opens := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(nil))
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
	if calls.calls.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("probes %d, opens %d: want one build under %d concurrent callers", calls.calls.Load(), opens.Load(), callers)
	}
}

func TestRepositoriesReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(map[string]string{repositoriesread.DSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], repositoriesread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want one missing piece naming the DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 {
		t.Fatalf("probes %d, opens %d: want no probe and no open without a DSN", calls.calls.Load(), opens.Load())
	}
}

func TestRepositoriesReaderSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env                           map[string]string
		writer, delta, collector      int
		supply, suppression, codeFlow int
		codeContent, status, impact   int
		want                          string
	}{
		"max without dsn":   {map[string]string{repositoriesread.DSNEnv: "", repositoriesread.MaxConnsEnv: "4"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, repositoriesread.MaxConnsEnv},
		"below floor":       {map[string]string{repositoriesread.MaxConnsEnv: "1"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, repositoriesread.MaxConnsEnv},
		"reader over share": {map[string]string{repositoriesread.MaxConnsEnv: "34"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, "+ repositories reader 34"},
		"joint over share":  {map[string]string{repositoriesread.MaxConnsEnv: "8"}, 18, 0, 4, 2, 2, 2, 0, 2, 2, "auth 0 + adminwrite 18 + delta-union reader 0 + collector-failure reader 4 + supply-chain reader 2 + supply-chain suppression writer 2 + code-flow reader 2 + code-content reader 0 + status reader 2 + impact reader 2 + repositories reader 8"},
		// Without the impact term this sum is exactly the 33 share;
		// its 2 connections tip the eleven-term sum over.
		"impact tips the sum": {map[string]string{repositoriesread.MaxConnsEnv: "4"}, 16, 3, 2, 2, 2, 2, 0, 2, 2, "+ impact reader 2 + repositories reader 4"},
		// Without the code-content term this sum is exactly the 33
		// share; its 2 connections tip the eleven-term sum over.
		"code-content tips the sum": {map[string]string{repositoriesread.MaxConnsEnv: "4"}, 14, 3, 2, 2, 2, 2, 2, 2, 2, "+ code-flow reader 2 + code-content reader 2 + status reader 2 + impact reader 2 + repositories reader 4"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, opens := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(tc.env))
			if tc.writer > 0 {
				b.adminMutation = &adminMutationRuntime{perReplicaConns: tc.writer}
			}
			b.deltaUnionPerReplicaConns = tc.delta
			if tc.collector > 0 {
				b.collectorFailureReader = &collectorFailureReaderRuntime{db: statusFakePool(t, tc.collector)}
			}
			if tc.supply > 0 {
				b.supplyChainReader = &supplyChainReaderRuntime{db: statusFakePool(t, tc.supply)}
			}
			if tc.suppression > 0 {
				b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{db: statusFakePool(t, tc.suppression)}
			}
			if tc.codeFlow > 0 {
				b.codeFlowReader = &codeFlowReaderRuntime{db: statusFakePool(t, tc.codeFlow)}
			}
			if tc.codeContent > 0 {
				b.codeStores = &codeStoresRuntime{stores: &codeStores{contentDB: statusFakePool(t, tc.codeContent)}}
			}
			if tc.status > 0 {
				b.statusReader = &statusReaderRuntime{db: statusFakePool(t, tc.status)}
			}
			if tc.impact > 0 {
				b.impactReader = &impactReaderRuntime{db: statusFakePool(t, tc.impact)}
			}
			_, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

// TestRepositoriesReaderElevenTermBoundary pins the full
// primary-line sum at the share: 14 + 3 + 2 + 2 + 2 + 2 + 0 + 2 +
// 2 + 4 = 33 still wires the pool (the code-content lane opened
// nothing here).
func TestRepositoriesReaderElevenTermBoundary(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(map[string]string{repositoriesread.MaxConnsEnv: "4"}))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 14}
	b.deltaUnionPerReplicaConns = 3
	b.collectorFailureReader = &collectorFailureReaderRuntime{db: statusFakePool(t, 2)}
	b.supplyChainReader = &supplyChainReaderRuntime{db: statusFakePool(t, 2)}
	b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{db: statusFakePool(t, 2)}
	b.codeFlowReader = &codeFlowReaderRuntime{db: statusFakePool(t, 2)}
	b.statusReader = &statusReaderRuntime{db: statusFakePool(t, 2)}
	b.impactReader = &impactReaderRuntime{db: statusFakePool(t, 2)}
	if reader, missing, err := rt.source(); err != nil || reader == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want the eleven-term sum of 33 to pass", reader, missing, err)
	}
}

func TestRepositoriesReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report repositoriesread.Report
		err    error
		want   string
		log    string
	}{
		"incompatible": {repositoriesread.Report{Verdict: repositoriesread.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil, "incompatible (missing: fact_records.payload)", `"verdict":"incompatible"`},
		"absent":       {repositoriesread.Report{Verdict: repositoriesread.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)", `"verdict":"absent"`},
		"timeout":      {repositoriesread.Report{}, context.DeadlineExceeded, "reason=timeout", `"reason":"timeout"`},
		"failed":       {repositoriesread.Report{}, errors.New("dial refused"), "reason=failed", `"reason":"failed"`},
		"connect":      {repositoriesread.Report{}, fmt.Errorf("probe: %w", reasonErr{"not_primary"}), "reason=connect_not_primary", `"reason":"connect_not_primary"`},
		"canceled":     {repositoriesread.Report{}, context.Canceled, "reason=canceled", `"reason":"canceled"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, logs, _, _ := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(nil))
			rt.probe = (&repositoriesProbeCalls{report: tc.report, err: tc.err}).probe
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
			if !strings.Contains(logs.String(), tc.log) {
				t.Fatalf("logs lack %s:\n%s", tc.log, logs.String())
			}
			if rt.db == nil || !strings.Contains(strings.Join(closerNames(b), ","), repositoriesReadPoolCloser) {
				t.Fatal("the pool must still open and record its closer on a failed probe")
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

	t.Run("joint overflow refuses", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestRepositoriesReaderRuntime(t, repositoriesReaderEnv(map[string]string{repositoriesread.MaxConnsEnv: "8"}))
		rt.b.adminMutation = &adminMutationRuntime{perReplicaConns: 26}
		if _, _, err := rt.source(); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("err = %v, want the primary-line refusal", err)
		}
	})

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

func TestImpactReaderPerReplicaConns(t *testing.T) {
	t.Parallel()

	if got := impactReaderPerReplicaConns(nil); got != 0 {
		t.Fatalf("nil boot = %d, want 0", got)
	}
	b := &boot{}
	if got := impactReaderPerReplicaConns(b); got != 0 {
		t.Fatalf("no lane = %d, want 0", got)
	}
	b.impactReader = &impactReaderRuntime{db: statusFakePool(t, 2)}
	if got := impactReaderPerReplicaConns(b); got != 2 {
		t.Fatalf("open pool = %d, want the pool ceiling", got)
	}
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
