// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Content reader runtime seams (epic eshu-hq/eshu-api#69 content
// section): the memoized source, the fourteen-term primary-line prefix
// (before semantic search validates the full sum), the probe
// policy and its closed reasons, the telemetry reuse order, and the
// boot refusals. Mirrors the repositories reader suite
// (repositories_reader_boot_seams_test.go).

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
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/contentread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// contentProbeCalls counts probe calls and answers a fixed report.
type contentProbeCalls struct {
	calls  atomic.Int32
	report contentread.Report
	err    error
}

func (c *contentProbeCalls) probe(context.Context, *sql.DB) (contentread.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// contentReaderDSN never resolves: Open does not dial, and these tests
// fake the boot probe, the one step that would.
const contentReaderDSN = "postgres://content_role:pw@127.0.0.1:1/eshu?sslmode=disable"

func contentReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{contentread.DSNEnv: contentReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestContentReaderRuntime builds a content-reader
// runtime over a fresh boot with a compatible probe; opens counts
// the pool opens.
func newTestContentReaderRuntime(t *testing.T, getenv func(string) string) (*contentReaderRuntime, *boot, *bytes.Buffer, *contentProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newContentReaderRuntime(b, srv, getenv, log)
	calls := &contentProbeCalls{report: contentread.Report{Verdict: contentread.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg contentread.Config, opts contentread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// TestContentReaderRuntimeDefaultsNilLog pins the logger
// default: a nil log still wires the production seams and the pool
// opens.
func TestContentReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newContentReaderRuntime(b, srv, contentReaderEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.probe == nil || rt.open == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production probe, open, and telemetry seams")
	}
	rt.probe = (&contentProbeCalls{report: contentread.Report{Verdict: contentread.VerdictCompatible}}).probe
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
}

func TestContentReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestContentReaderRuntime(t, contentReaderEnv(nil))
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
	if got := strings.Join(closerNames(b), ","); got != contentReadPoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"content reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"msg":"content schema probe passed"`,
		`"role":"content reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_db_pool_max_open_connections{|pool="content_read"`:                        2,
		`eshu_api_db_pool_connect_failures_total{|pool="content_read",reason="not_primary"`: 0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Fatalf("GET /metrics %s%s = %d, want %d", name, label, got, want)
		}
	}
}

// TestContentReaderSourceConcurrentSingleFlight pins the
// memoized source under concurrent calls: 16 concurrent callers
// share one build — one probe, one open — and every caller gets
// the same reader. The boot calls source once, sequentially; this
// pins the memoization for any future leaf that retains the
// source.
func TestContentReaderSourceConcurrentSingleFlight(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestContentReaderRuntime(t, contentReaderEnv(nil))
	const callers = 16
	type outcome struct {
		reader  *contentReader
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

func TestContentReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestContentReaderRuntime(t, contentReaderEnv(map[string]string{contentread.DSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], contentread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want one missing piece naming the DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 {
		t.Fatalf("probes %d, opens %d: want no probe and no open without a DSN", calls.calls.Load(), opens.Load())
	}
}

func TestContentReaderSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env   map[string]string
		terms contentPredecessors
		want  string
	}{
		"max without dsn":   {map[string]string{contentread.DSNEnv: "", contentread.MaxConnsEnv: "4"}, contentPredecessors{}, contentread.MaxConnsEnv},
		"below floor":       {map[string]string{contentread.MaxConnsEnv: "1"}, contentPredecessors{}, contentread.MaxConnsEnv},
		"reader over share": {map[string]string{contentread.MaxConnsEnv: "125"}, contentPredecessors{}, "+ content reader 125"},
		"joint over share": {
			map[string]string{contentread.MaxConnsEnv: "8"},
			contentPredecessors{writer: 107, collector: 4, supply: 2, suppression: 2, codeFlow: 2, status: 2, impact: 2},
			"auth 0 + adminwrite 107 + delta-union reader 0 + collector-failure reader 4 + supply-chain reader 2 + supply-chain suppression writer 2 + code-flow reader 2 + code-content reader 0 + status reader 2 + impact reader 2 + repositories reader 0 + findings reader 0 + package registry reader 0 + content reader 8",
		},
		// Without the repositories term this sum is exactly the 124
		// share; its 2 connections tip the fourteen-term prefix sum over.
		"repositories tips the sum": {
			map[string]string{contentread.MaxConnsEnv: "2"},
			contentPredecessors{writer: 105, delta: 3, collector: 2, supply: 2, suppression: 2, codeFlow: 2, codeContent: 2, status: 2, impact: 2, repositories: 2},
			"+ impact reader 2 + repositories reader 2 + findings reader 0 + package registry reader 0 + content reader 2",
		},
		// The same 124 without the findings term, which tips it over.
		"findings tips the sum": {
			map[string]string{contentread.MaxConnsEnv: "2"},
			contentPredecessors{writer: 105, delta: 3, collector: 2, supply: 2, suppression: 2, codeFlow: 2, codeContent: 2, status: 2, impact: 2, findings: 2},
			"+ repositories reader 0 + findings reader 2 + package registry reader 0 + content reader 2",
		},
		// The same 124; the package-registry term, opened just before
		// this lane, tips it over.
		"package registry tips the sum": {
			map[string]string{contentread.MaxConnsEnv: "2"},
			contentPredecessors{writer: 105, delta: 3, collector: 2, supply: 2, suppression: 2, codeFlow: 2, codeContent: 2, status: 2, impact: 2, packageRegistry: 2},
			"+ findings reader 0 + package registry reader 2 + content reader 2",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, opens := newTestContentReaderRuntime(t, contentReaderEnv(tc.env))
			tc.terms.attach(t, b)
			_, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

// contentPredecessors is the per-replica demand of every earlier
// primary-line pool, attached to a test boot as fake pools.
type contentPredecessors struct {
	auth, writer, delta, collector, supply  int
	suppression                             int
	codeFlow, codeContent, status, impact   int
	repositories, findings, packageRegistry int
}

func (p contentPredecessors) attach(t *testing.T, b *boot) {
	t.Helper()
	if p.auth > 0 {
		cfg, err := authwrite.LoadConfig(func(k string) string {
			return map[string]string{
				authwrite.SessionDSNEnv:      strings.Replace(unreachableDSN, "%s", "auth_session", 1),
				authwrite.SessionMaxConnsEnv: fmt.Sprint(p.auth),
			}[k]
		})
		if err != nil {
			t.Fatal(err)
		}
		pools, err := authwrite.Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pools.Close() })
		b.authPools = pools
	}
	if p.writer > 0 {
		b.adminMutation = &adminMutationRuntime{perReplicaConns: p.writer}
	}
	b.deltaUnionPerReplicaConns = p.delta
	if p.collector > 0 {
		b.collectorFailureReader = &collectorFailureReaderRuntime{db: statusFakePool(t, p.collector)}
	}
	if p.supply > 0 {
		b.supplyChainReader = &supplyChainReaderRuntime{db: statusFakePool(t, p.supply)}
	}
	if p.suppression > 0 {
		b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{db: statusFakePool(t, p.suppression)}
	}
	if p.codeFlow > 0 {
		b.codeFlowReader = &codeFlowReaderRuntime{db: statusFakePool(t, p.codeFlow)}
	}
	if p.codeContent > 0 {
		b.codeStores = &codeStoresRuntime{stores: &codeStores{contentDB: statusFakePool(t, p.codeContent)}}
	}
	if p.status > 0 {
		b.statusReader = &statusReaderRuntime{db: statusFakePool(t, p.status)}
	}
	if p.impact > 0 {
		b.impactReader = &impactReaderRuntime{db: statusFakePool(t, p.impact)}
	}
	if p.repositories > 0 {
		b.repositoriesReader = &repositoriesReaderRuntime{db: statusFakePool(t, p.repositories)}
	}
	if p.findings > 0 {
		b.findingsReader = &findingsReaderRuntime{db: statusFakePool(t, p.findings)}
	}
	if p.packageRegistry > 0 {
		b.packageRegistryReader = &packageRegistryReaderRuntime{db: statusFakePool(t, p.packageRegistry)}
	}
}

// TestContentReaderFourteenTermBoundary pins the full primary-line
// sum at the share, in boot order: auth 4 + adminwrite 95 +
// delta-union 3 + collector-failure 2 + supply-chain 2 + suppression
// 2 + code-flow 2 + code-content 2 + status 2 + impact 2 +
// repositories 2 + findings 2 + package registry 2 + content 2 = 124
// still wires the pool. Every term is nonzero, so dropping any one of
// the fourteen logs a smaller total.
func TestContentReaderFourteenTermBoundary(t *testing.T) {
	t.Parallel()

	rt, b, logs, _, _ := newTestContentReaderRuntime(t, contentReaderEnv(nil))
	contentPredecessors{auth: 4, writer: 95, delta: 3, collector: 2, supply: 2, suppression: 2, codeFlow: 2, codeContent: 2, status: 2, impact: 2, repositories: 2, findings: 2, packageRegistry: 2}.attach(t, b)
	if reader, missing, err := rt.source(); err != nil || reader == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want the fourteen-term prefix sum of 124 to pass", reader, missing, err)
	}
	// The log carries the fleet connection total, so it pins the sum
	// at the share: any dropped or shrunk term logs a smaller one.
	want := fmt.Sprintf(`"primary_line_total":%d}`, poolbudget.PrimaryLine(124).Total())
	if !strings.Contains(logs.String(), want) {
		t.Fatalf("logs lack %s:\n%s", want, logs.String())
	}
}

func TestContentReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report contentread.Report
		err    error
		want   string
		log    string
	}{
		"incompatible": {contentread.Report{Verdict: contentread.VerdictIncompatible, Missing: []string{"content_files.content_lower"}}, nil, "incompatible (missing: content_files.content_lower)", `"verdict":"incompatible"`},
		"absent":       {contentread.Report{Verdict: contentread.VerdictAbsent, Missing: []string{"table content_files"}}, nil, "absent (missing: table content_files)", `"verdict":"absent"`},
		"timeout":      {contentread.Report{}, context.DeadlineExceeded, "reason=timeout", `"reason":"timeout"`},
		"failed":       {contentread.Report{}, errors.New("dial refused"), "reason=failed", `"reason":"failed"`},
		"connect":      {contentread.Report{}, fmt.Errorf("probe: %w", reasonErr{"not_primary"}), "reason=connect_not_primary", `"reason":"connect_not_primary"`},
		"canceled":     {contentread.Report{}, context.Canceled, "reason=canceled", `"reason":"canceled"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, logs, _, _ := newTestContentReaderRuntime(t, contentReaderEnv(nil))
			rt.probe = (&contentProbeCalls{report: tc.report, err: tc.err}).probe
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
			if !strings.Contains(logs.String(), tc.log) {
				t.Fatalf("logs lack %s:\n%s", tc.log, logs.String())
			}
			if rt.db == nil || !strings.Contains(strings.Join(closerNames(b), ","), contentReadPoolCloser) {
				t.Fatal("the pool must still open and record its closer on a failed probe")
			}
		})
	}
}

// TestContentReaderReusesBootTelemetry pins the telemetry
// order: every predecessor lane's providers are reused before the
// content lane builds its own, and reuse records no
// telemetry closer.
func TestContentReaderReusesBootTelemetry(t *testing.T) {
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
		"package registry reader": func(b *boot, tel *telemetry) {
			b.packageRegistryReader = &packageRegistryReaderRuntime{tel: tel}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestContentReaderRuntime(t, contentReaderEnv(nil))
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

func TestContentReaderBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("joint overflow refuses", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestContentReaderRuntime(t, contentReaderEnv(map[string]string{contentread.MaxConnsEnv: "8"}))
		rt.b.adminMutation = &adminMutationRuntime{perReplicaConns: 117}
		if _, _, err := rt.source(); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("err = %v, want the primary-line refusal", err)
		}
	})

	t.Run("otel failure refuses", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestContentReaderRuntime(t, contentReaderEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, errContentSeamBoom
		}
		if _, _, err := rt.source(); !errors.Is(err, errContentSeamBoom) {
			t.Fatalf("err = %v, want the telemetry refusal", err)
		}
	})
}

func TestPackageRegistryReaderPerReplicaConns(t *testing.T) {
	t.Parallel()

	if got := packageRegistryReaderPerReplicaConns(nil); got != 0 {
		t.Fatalf("nil boot = %d, want 0", got)
	}
	b := &boot{}
	if got := packageRegistryReaderPerReplicaConns(b); got != 0 {
		t.Fatalf("no lane = %d, want 0", got)
	}
	b.packageRegistryReader = &packageRegistryReaderRuntime{}
	if got := packageRegistryReaderPerReplicaConns(b); got != 0 {
		t.Fatalf("lane without a pool = %d, want 0", got)
	}
	b.packageRegistryReader = &packageRegistryReaderRuntime{db: statusFakePool(t, 2)}
	if got := packageRegistryReaderPerReplicaConns(b); got != 2 {
		t.Fatalf("open pool = %d, want the pool ceiling", got)
	}
}

func TestContentLaneReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	for name, tc := range map[string]struct {
		source     contentReaderSource
		wantMiss   string
		wantErr    error
		wantReader bool
	}{
		"nil source":          {nil, "content reader (no source in this build)", nil, false},
		"source returns none": {(&countingContentSource{}).source, "content reader (source returned none)", nil, false},
		"reader without pool": {(&countingContentSource{reader: &contentReader{}}).source, "content reader (source returned none)", nil, true},
		"source error":        {(&countingContentSource{err: errContentSeamBoom}).source, "", errContentSeamBoom, false},
		"missing passes":      {(&countingContentSource{missing: []string{"reader pool (ESHU_API_CONTENT_READ_DSN)"}}).source, "reader pool (ESHU_API_CONTENT_READ_DSN)", nil, false},
		"ready":               {(&countingContentSource{reader: &contentReader{DB: pool}}).source, "", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reader, missing, err := contentLaneReader(tc.source)
			if !errors.Is(err, tc.wantErr) || (reader != nil) != tc.wantReader {
				t.Fatalf("contentLaneReader = (%v, %v, %v), want reader=%v err=%v", reader, missing, err, tc.wantReader, tc.wantErr)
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
