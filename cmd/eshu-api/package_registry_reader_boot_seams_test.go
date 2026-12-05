// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Package-registry reader runtime seams (epic eshu-hq/eshu-api#69,
// #248-#254): the memoized source, the thirteen-term primary-line
// budget (this lane opens after the findings reader and before the
// content reader, so it validates the thirteen-term prefix), the
// probe policy and its closed reasons, the telemetry reuse order, and
// the boot refusals. Mirrors the
// repositories reader suite (repositories_reader_boot_seams_test.go).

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
	"github.com/eshu-hq/eshu-api/internal/packageregistryread"
)

// errPackageRegistrySeamBoom is the fixed seam failure the
// boot-refusal legs feed.
var errPackageRegistrySeamBoom = errors.New("package registry seam refused")

// packageRegistryProbeCalls counts probe calls and answers a fixed report.
type packageRegistryProbeCalls struct {
	calls  atomic.Int32
	report packageregistryread.Report
	err    error
}

func (c *packageRegistryProbeCalls) probe(context.Context, *sql.DB) (packageregistryread.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// packageRegistryReaderDSN never resolves: the pool never dials at boot.
const packageRegistryReaderDSN = "postgres://package_registry_role:pw@127.0.0.1:1/eshu?sslmode=disable"

func packageRegistryReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{packageregistryread.DSNEnv: packageRegistryReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestPackageRegistryReaderRuntime builds a package-registry-reader
// runtime over a fresh boot with a compatible probe; opens counts
// the pool opens.
func newTestPackageRegistryReaderRuntime(t *testing.T, getenv func(string) string) (*packageRegistryReaderRuntime, *boot, *bytes.Buffer, *packageRegistryProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newPackageRegistryReaderRuntime(b, srv, getenv, log)
	calls := &packageRegistryProbeCalls{report: packageregistryread.Report{Verdict: packageregistryread.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg packageregistryread.Config, opts packageregistryread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// TestPackageRegistryReaderRuntimeDefaultsNilLog pins the logger
// default: a nil log still wires the production seams and the pool
// opens.
func TestPackageRegistryReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newPackageRegistryReaderRuntime(b, srv, packageRegistryReaderEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.probe == nil || rt.open == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production probe, open, and telemetry seams")
	}
	rt.probe = (&packageRegistryProbeCalls{report: packageregistryread.Report{Verdict: packageregistryread.VerdictCompatible}}).probe
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
}

func TestPackageRegistryReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(nil))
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
	if got := strings.Join(closerNames(b), ","); got != packageRegistryReadPoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"package registry reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"msg":"package registry schema probe passed"`,
		`"role":"package registry reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_db_pool_max_open_connections{|pool="package_registry_read"`:                        2,
		`eshu_api_db_pool_connect_failures_total{|pool="package_registry_read",reason="not_primary"`: 0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Fatalf("GET /metrics %s%s = %d, want %d", name, label, got, want)
		}
	}
}

// TestPackageRegistryReaderSourceConcurrentSingleFlight pins the
// memoized source under concurrent calls: 16 concurrent callers
// share one build — one probe, one open — and every caller gets
// the same reader. The boot calls source once, sequentially; this
// pins the memoization for any future leaf that retains the
// source.
func TestPackageRegistryReaderSourceConcurrentSingleFlight(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(nil))
	const callers = 16
	type outcome struct {
		reader  *packageRegistryReader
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

func TestPackageRegistryReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(map[string]string{packageregistryread.DSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], packageregistryread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want one missing piece naming the DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 {
		t.Fatalf("probes %d, opens %d: want no probe and no open without a DSN", calls.calls.Load(), opens.Load())
	}
}

func TestPackageRegistryReaderSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env                           map[string]string
		writer, delta, collector      int
		supply, suppression, codeFlow int
		codeContent, status, impact   int
		repositories, findings        int
		want                          string
	}{
		"max without dsn":   {map[string]string{packageregistryread.DSNEnv: "", packageregistryread.MaxConnsEnv: "4"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, packageregistryread.MaxConnsEnv},
		"below floor":       {map[string]string{packageregistryread.MaxConnsEnv: "1"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, packageregistryread.MaxConnsEnv},
		"reader over share": {map[string]string{packageregistryread.MaxConnsEnv: "125"}, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, "+ package registry reader 125"},
		"joint over share":  {map[string]string{packageregistryread.MaxConnsEnv: "8"}, 109, 0, 4, 2, 2, 2, 0, 2, 2, 2, 0, "auth 0 + adminwrite 109 + delta-union reader 0 + collector-failure reader 4 + supply-chain reader 2 + supply-chain suppression writer 2 + code-flow reader 2 + code-content reader 0 + status reader 2 + impact reader 2 + repositories reader 2 + findings reader 0 + package registry reader 8"},
		// Without the findings term this sum is exactly the 124 share
		// (120 + 4); its 2 connections tip the thirteen-term sum over.
		"findings tips the sum": {map[string]string{packageregistryread.MaxConnsEnv: "4"}, 103, 3, 2, 2, 2, 2, 0, 2, 2, 2, 2, "+ repositories reader 2 + findings reader 2 + package registry reader 4"},
		// Without the repositories term this sum is exactly the 124
		// share (120 + 4); its 2 connections tip the sum over.
		"repositories tips the sum": {map[string]string{packageregistryread.MaxConnsEnv: "4"}, 105, 3, 2, 2, 2, 2, 0, 2, 2, 2, 0, "+ repositories reader 2 + findings reader 0 + package registry reader 4"},
		// Without the impact term this sum is exactly the 124 share.
		"impact tips the sum": {map[string]string{packageregistryread.MaxConnsEnv: "4"}, 107, 3, 2, 2, 2, 2, 0, 2, 2, 0, 0, "+ impact reader 2 + repositories reader 0 + findings reader 0 + package registry reader 4"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, opens := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(tc.env))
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
			if tc.findings > 0 {
				b.findingsReader = &findingsReaderRuntime{db: statusFakePool(t, tc.findings)}
			}
			_, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

// TestPackageRegistryReaderThirteenTermBoundary pins the
// thirteen-term primary-line prefix at the share: 101 + 3 + 2 + 2 +
// 2 + 2 + 0 + 2 + 2 + 2 + 2 + 4 = 124 still wires the pool (the auth
// and code-content lanes opened nothing here), and this prefix check
// sees every earlier term, the findings reader's included (the
// semantic search lane validates the full sum).
func TestPackageRegistryReaderThirteenTermBoundary(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(map[string]string{packageregistryread.MaxConnsEnv: "4"}))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 101}
	b.deltaUnionPerReplicaConns = 3
	b.collectorFailureReader = &collectorFailureReaderRuntime{db: statusFakePool(t, 2)}
	b.supplyChainReader = &supplyChainReaderRuntime{db: statusFakePool(t, 2)}
	b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{db: statusFakePool(t, 2)}
	b.codeFlowReader = &codeFlowReaderRuntime{db: statusFakePool(t, 2)}
	b.statusReader = &statusReaderRuntime{db: statusFakePool(t, 2)}
	b.impactReader = &impactReaderRuntime{db: statusFakePool(t, 2)}
	b.repositoriesReader = &repositoriesReaderRuntime{db: statusFakePool(t, 2)}
	b.findingsReader = &findingsReaderRuntime{db: statusFakePool(t, 2)}
	if reader, missing, err := rt.source(); err != nil || reader == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want the thirteen-term sum of 124 to pass", reader, missing, err)
	}
}

func TestPackageRegistryReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report packageregistryread.Report
		err    error
		want   string
		log    string
	}{
		"incompatible": {packageregistryread.Report{Verdict: packageregistryread.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil, "incompatible (missing: fact_records.payload)", `"verdict":"incompatible"`},
		"absent":       {packageregistryread.Report{Verdict: packageregistryread.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent (missing: table fact_records)", `"verdict":"absent"`},
		"timeout":      {packageregistryread.Report{}, context.DeadlineExceeded, "reason=timeout", `"reason":"timeout"`},
		"failed":       {packageregistryread.Report{}, errors.New("dial refused"), "reason=failed", `"reason":"failed"`},
		"connect":      {packageregistryread.Report{}, fmt.Errorf("probe: %w", reasonErr{"not_primary"}), "reason=connect_not_primary", `"reason":"connect_not_primary"`},
		"canceled":     {packageregistryread.Report{}, context.Canceled, "reason=canceled", `"reason":"canceled"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, logs, _, _ := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(nil))
			rt.probe = (&packageRegistryProbeCalls{report: tc.report, err: tc.err}).probe
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
			if !strings.Contains(logs.String(), tc.log) {
				t.Fatalf("logs lack %s:\n%s", tc.log, logs.String())
			}
			if rt.db == nil || !strings.Contains(strings.Join(closerNames(b), ","), packageRegistryReadPoolCloser) {
				t.Fatal("the pool must still open and record its closer on a failed probe")
			}
		})
	}
}

// TestPackageRegistryReaderReusesBootTelemetry pins the telemetry
// order: every predecessor lane's providers are reused before the
// package-registry lane builds its own, and reuse records no
// telemetry closer.
func TestPackageRegistryReaderReusesBootTelemetry(t *testing.T) {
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
		"findings reader": func(b *boot, tel *telemetry) { b.findingsReader = &findingsReaderRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(nil))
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

func TestPackageRegistryReaderBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("joint overflow refuses", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(map[string]string{packageregistryread.MaxConnsEnv: "8"}))
		rt.b.adminMutation = &adminMutationRuntime{perReplicaConns: 117}
		if _, _, err := rt.source(); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("err = %v, want the primary-line refusal", err)
		}
	})

	t.Run("otel failure refuses", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestPackageRegistryReaderRuntime(t, packageRegistryReaderEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errPackageRegistrySeamBoom
		}
		if _, _, err := rt.source(); !errors.Is(err, errPackageRegistrySeamBoom) {
			t.Fatalf("err = %v, want the telemetry refusal", err)
		}
	})
}

func TestFindingsReaderPerReplicaConns(t *testing.T) {
	t.Parallel()

	if got := findingsReaderPerReplicaConns(nil); got != 0 {
		t.Fatalf("nil boot = %d, want 0", got)
	}
	b := &boot{}
	if got := findingsReaderPerReplicaConns(b); got != 0 {
		t.Fatalf("no lane = %d, want 0", got)
	}
	b.findingsReader = &findingsReaderRuntime{}
	if got := findingsReaderPerReplicaConns(b); got != 0 {
		t.Fatalf("lane without a pool = %d, want 0", got)
	}
	b.findingsReader = &findingsReaderRuntime{db: statusFakePool(t, 2)}
	if got := findingsReaderPerReplicaConns(b); got != 2 {
		t.Fatalf("open pool = %d, want the pool ceiling", got)
	}
}

func TestPackageRegistryLaneReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	for name, tc := range map[string]struct {
		source     packageRegistryReaderSource
		wantMiss   string
		wantErr    error
		wantReader bool
	}{
		"nil source":          {nil, "package registry reader (no source in this build)", nil, false},
		"source returns none": {(&countingPackageRegistrySource{}).source, "package registry reader (source returned none)", nil, false},
		"reader without pool": {(&countingPackageRegistrySource{reader: &packageRegistryReader{}}).source, "package registry reader (source returned none)", nil, true},
		"source error":        {(&countingPackageRegistrySource{err: errPackageRegistrySeamBoom}).source, "", errPackageRegistrySeamBoom, false},
		"missing passes":      {(&countingPackageRegistrySource{missing: []string{"reader pool (ESHU_API_PACKAGE_REGISTRY_READ_DSN)"}}).source, "reader pool (ESHU_API_PACKAGE_REGISTRY_READ_DSN)", nil, false},
		"ready":               {(&countingPackageRegistrySource{reader: &packageRegistryReader{DB: pool}}).source, "", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reader, missing, err := packageRegistryLaneReader(tc.source)
			if !errors.Is(err, tc.wantErr) || (reader != nil) != tc.wantReader {
				t.Fatalf("packageRegistryLaneReader = (%v, %v, %v), want reader=%v err=%v", reader, missing, err, tc.wantReader, tc.wantErr)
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

// countingPackageRegistrySource is the seam-counting fake for the
// package-registry lane reader source.
type countingPackageRegistrySource struct {
	reader  *packageRegistryReader
	missing []string
	err     error
	calls   int
}

func (c *countingPackageRegistrySource) source() (*packageRegistryReader, []string, error) {
	c.calls++
	if c.err != nil {
		return nil, nil, c.err
	}
	if len(c.missing) > 0 {
		return nil, c.missing, nil
	}
	return c.reader, nil, nil
}
