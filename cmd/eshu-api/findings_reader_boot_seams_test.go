// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Findings reader runtime seams (epic eshu-hq/eshu-api#69
// findings drive PR1): the memoized source, the twelve-term
// primary-line budget (this lane is the twelfth term, so it validates
// the twelve-term prefix; the package-registry, content, semantic
// search, work-item evidence, service-catalog, Wave 2
// manifest/correlations/incident, codeowners, and compare readers open
// after it, and compare validates the full twenty-two-term sum),
// the probe policy and its closed reasons, the telemetry reuse order,
// and the boot refusals. Mirrors the
// repositories reader suite (repositories_reader_boot_seams_test.go)
// with the repositories reader as the twelfth term's predecessor.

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
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// errFindingsSeamBoom is the fixed seam failure the
// boot-refusal legs feed.
var errFindingsSeamBoom = errors.New("findings seam refused")

// findingsProbeCalls counts probe calls and answers a fixed report.
type findingsProbeCalls struct {
	calls  atomic.Int32
	report findingsread.Report
	err    error
}

func (c *findingsProbeCalls) probe(context.Context, *sql.DB) (findingsread.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// findingsReaderDSN never resolves: the pool never dials at boot.
const findingsReaderDSN = "postgres://findings_role:pw@127.0.0.1:1/eshu?sslmode=disable"

func findingsReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{findingsread.DSNEnv: findingsReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestFindingsReaderRuntime builds a findings-reader
// runtime over a fresh boot with a compatible probe; opens counts
// the pool opens.
func newTestFindingsReaderRuntime(t *testing.T, getenv func(string) string) (*findingsReaderRuntime, *boot, *bytes.Buffer, *findingsProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newFindingsReaderRuntime(b, srv, getenv, log)
	calls := &findingsProbeCalls{report: findingsread.Report{Verdict: findingsread.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg findingsread.Config, opts findingsread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// TestFindingsReaderRuntimeDefaultsNilLog pins the logger
// default: a nil log still wires the production seams and the pool
// opens.
func TestFindingsReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newFindingsReaderRuntime(b, srv, findingsReaderEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.probe == nil || rt.open == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production probe, open, and telemetry seams")
	}
	rt.probe = (&findingsProbeCalls{report: findingsread.Report{Verdict: findingsread.VerdictCompatible}}).probe
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
}

func TestFindingsReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestFindingsReaderRuntime(t, findingsReaderEnv(nil))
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
	if got := strings.Join(closerNames(b), ","); got != findingsReadPoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"findings reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"msg":"findings schema probe passed"`,
		`"role":"findings reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_db_pool_max_open_connections{|pool="findings_read"`:                        2,
		`eshu_api_db_pool_connect_failures_total{|pool="findings_read",reason="not_primary"`: 0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Fatalf("GET /metrics %s%s = %d, want %d", name, label, got, want)
		}
	}
}

// TestFindingsReaderSourceConcurrentSingleFlight pins the
// memoized source under concurrent calls: 16 concurrent callers
// share one build — one probe, one open — and every caller gets
// the same reader. The boot calls source once, sequentially; this
// pins the memoization for any future leaf that retains the
// source.
func TestFindingsReaderSourceConcurrentSingleFlight(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestFindingsReaderRuntime(t, findingsReaderEnv(nil))
	const callers = 16
	type outcome struct {
		reader  *findingsReader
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

func TestFindingsReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestFindingsReaderRuntime(t, findingsReaderEnv(map[string]string{findingsread.DSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], findingsread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want one missing piece naming the DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 {
		t.Fatalf("probes %d, opens %d: want no probe and no open without a DSN", calls.calls.Load(), opens.Load())
	}
}

func TestFindingsReaderSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env                           map[string]string
		writer, delta, collector      int
		supply, suppression, codeFlow int
		codeContent, status, impact   int
		repositories                  int
		want                          string
	}{
		"max without dsn":   {map[string]string{findingsread.DSNEnv: "", findingsread.MaxConnsEnv: "4"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, findingsread.MaxConnsEnv},
		"below floor":       {map[string]string{findingsread.MaxConnsEnv: "1"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, findingsread.MaxConnsEnv},
		"reader over share": {map[string]string{findingsread.MaxConnsEnv: "125"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, "+ findings reader 125"},
		"joint over share":  {map[string]string{findingsread.MaxConnsEnv: "8"}, 107, 0, 4, 2, 2, 2, 0, 2, 2, 2, "auth 0 + adminwrite 107 + delta-union reader 0 + collector-failure reader 4 + supply-chain reader 2 + supply-chain suppression writer 2 + code-flow reader 2 + code-content reader 0 + status reader 2 + impact reader 2 + repositories reader 2 + findings reader 8"},
		// Without the repositories term this sum is exactly the 124
		// share; its 2 connections tip the twelve-term sum over.
		"repositories tips the sum": {map[string]string{findingsread.MaxConnsEnv: "2"}, 105, 3, 2, 2, 2, 2, 2, 2, 2, 2, "+ impact reader 2 + repositories reader 2 + findings reader 2"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, opens := newTestFindingsReaderRuntime(t, findingsReaderEnv(tc.env))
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
			if tc.repositories > 0 {
				b.repositoriesReader = &repositoriesReaderRuntime{db: statusFakePool(t, tc.repositories)}
			}
			_, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

// TestFindingsReaderTwelveTermBoundary pins the findings lane's
// twelve-term primary-line prefix at the share: auth 4 + adminwrite 97 +
// delta-union 3 + collector-failure 2 + supply-chain 2 + suppression
// 2 + code-flow 2 + code-content 2 + status 2 + impact 2 +
// repositories 2 + findings 4 = 124 still wires the pool (the codeowners
// lane validates the full sum). Every term is nonzero, so dropping any
// one of the twelve logs a smaller total.
func TestFindingsReaderTwelveTermBoundary(t *testing.T) {
	t.Parallel()

	rt, b, logs, _, _ := newTestFindingsReaderRuntime(t, findingsReaderEnv(map[string]string{findingsread.MaxConnsEnv: "4"}))
	contentPredecessors{auth: 4, writer: 97, delta: 3, collector: 2, supply: 2, suppression: 2, codeFlow: 2, codeContent: 2, status: 2, impact: 2, repositories: 2}.attach(t, b)
	if reader, missing, err := rt.source(); err != nil || reader == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want the twelve-term sum of 124 to pass", reader, missing, err)
	}
	// The log carries the fleet connection total, so it pins the sum
	// at the share: any dropped or shrunk term logs a smaller one.
	want := fmt.Sprintf(`"primary_line_total":%d}`, poolbudget.PrimaryLine(124).Total())
	if !strings.Contains(logs.String(), want) {
		t.Fatalf("logs lack %s:\n%s", want, logs.String())
	}
}

func TestFindingsReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report findingsread.Report
		err    error
		want   string
		log    string
	}{
		"incompatible": {findingsread.Report{Verdict: findingsread.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil, "incompatible (missing: fact_records.payload)", `"verdict":"incompatible"`},
		"absent":       {findingsread.Report{Verdict: findingsread.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)", `"verdict":"absent"`},
		"timeout":      {findingsread.Report{}, context.DeadlineExceeded, "reason=timeout", `"reason":"timeout"`},
		"failed":       {findingsread.Report{}, errors.New("dial refused"), "reason=failed", `"reason":"failed"`},
		"connect":      {findingsread.Report{}, fmt.Errorf("probe: %w", reasonErr{"not_primary"}), "reason=connect_not_primary", `"reason":"connect_not_primary"`},
		"canceled":     {findingsread.Report{}, context.Canceled, "reason=canceled", `"reason":"canceled"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, logs, _, _ := newTestFindingsReaderRuntime(t, findingsReaderEnv(nil))
			rt.probe = (&findingsProbeCalls{report: tc.report, err: tc.err}).probe
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
			if !strings.Contains(logs.String(), tc.log) {
				t.Fatalf("logs lack %s:\n%s", tc.log, logs.String())
			}
			if rt.db == nil || !strings.Contains(strings.Join(closerNames(b), ","), findingsReadPoolCloser) {
				t.Fatal("the pool must still open and record its closer on a failed probe")
			}
		})
	}
}

// TestFindingsReaderReusesBootTelemetry pins the telemetry
// order: every predecessor lane's providers are reused before the
// findings lane builds its own, and reuse records no
// telemetry closer.
func TestFindingsReaderReusesBootTelemetry(t *testing.T) {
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
		"repositories reader": func(b *boot, tel *telemetry) {
			b.repositoriesReader = &repositoriesReaderRuntime{tel: tel}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestFindingsReaderRuntime(t, findingsReaderEnv(nil))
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

func TestFindingsReaderBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("joint overflow refuses", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestFindingsReaderRuntime(t, findingsReaderEnv(map[string]string{findingsread.MaxConnsEnv: "8"}))
		rt.b.adminMutation = &adminMutationRuntime{perReplicaConns: 117}
		if _, _, err := rt.source(); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("err = %v, want the primary-line refusal", err)
		}
	})

	t.Run("otel failure refuses", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestFindingsReaderRuntime(t, findingsReaderEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errFindingsSeamBoom
		}
		if _, _, err := rt.source(); !errors.Is(err, errFindingsSeamBoom) {
			t.Fatalf("err = %v, want the telemetry refusal", err)
		}
	})
}

func TestRepositoriesReaderPerReplicaConns(t *testing.T) {
	t.Parallel()

	if got := repositoriesReaderPerReplicaConns(nil); got != 0 {
		t.Fatalf("nil boot = %d, want 0", got)
	}
	b := &boot{}
	if got := repositoriesReaderPerReplicaConns(b); got != 0 {
		t.Fatalf("no lane = %d, want 0", got)
	}
	b.repositoriesReader = &repositoriesReaderRuntime{}
	if got := repositoriesReaderPerReplicaConns(b); got != 0 {
		t.Fatalf("lane without a pool = %d, want 0", got)
	}
	b.repositoriesReader = &repositoriesReaderRuntime{db: statusFakePool(t, 2)}
	if got := repositoriesReaderPerReplicaConns(b); got != 2 {
		t.Fatalf("open pool = %d, want the pool ceiling", got)
	}
}

func TestFindingsLaneReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	for name, tc := range map[string]struct {
		source     findingsReaderSource
		wantMiss   string
		wantErr    error
		wantReader bool
	}{
		"nil source":          {nil, "findings reader (no source in this build)", nil, false},
		"source returns none": {(&countingFindingsSource{}).source, "findings reader (source returned none)", nil, false},
		"reader without pool": {(&countingFindingsSource{reader: &findingsReader{}}).source, "findings reader (source returned none)", nil, true},
		"source error":        {(&countingFindingsSource{err: errFindingsSeamBoom}).source, "", errFindingsSeamBoom, false},
		"missing passes":      {(&countingFindingsSource{missing: []string{"reader pool (ESHU_API_FINDINGS_READ_DSN)"}}).source, "reader pool (ESHU_API_FINDINGS_READ_DSN)", nil, false},
		"ready":               {(&countingFindingsSource{reader: &findingsReader{DB: pool}}).source, "", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reader, missing, err := findingsLaneReader(tc.source)
			if !errors.Is(err, tc.wantErr) || (reader != nil) != tc.wantReader {
				t.Fatalf("findingsLaneReader = (%v, %v, %v), want reader=%v err=%v", reader, missing, err, tc.wantReader, tc.wantErr)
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

func TestFindingsReaderIaCDeadMinConnsEnforcement(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		requireMin int
		env        map[string]string
		wantErr    bool
		wantMiss   bool
		wantOpens  int32
	}{
		"require 4 unset DSN":     {4, map[string]string{findingsread.DSNEnv: ""}, false, true, 0},
		"require 4 default 2":     {4, nil, true, false, 0},
		"require 4 explicit 2":    {4, map[string]string{findingsread.MaxConnsEnv: "2"}, true, false, 0},
		"require 4 explicit 3":    {4, map[string]string{findingsread.MaxConnsEnv: "3"}, true, false, 0},
		"require 4 explicit 4":    {4, map[string]string{findingsread.MaxConnsEnv: "4"}, false, false, 1},
		"require 0 default 2":     {0, nil, false, false, 1},
		"require 4 max 5 allowed": {4, map[string]string{findingsread.MaxConnsEnv: "5"}, false, false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, _, _, calls, opens := newTestFindingsReaderRuntime(t, findingsReaderEnv(tc.env))
			rt.requireMinConns = tc.requireMin
			reader, missing, err := rt.source()
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr=%v", err, tc.wantErr)
			}
			if (len(missing) > 0) != tc.wantMiss {
				t.Fatalf("missing = %v, wantMiss=%v", missing, tc.wantMiss)
			}
			if !tc.wantErr && !tc.wantMiss && (reader == nil || reader.DB == nil || calls.calls.Load() != 1) {
				t.Fatalf("ready reader = %v, probes = %d, want ready reader and 1 probe", reader, calls.calls.Load())
			}
			if opens.Load() != tc.wantOpens {
				t.Fatalf("opens = %d, want %d", opens.Load(), tc.wantOpens)
			}
		})
	}
}
