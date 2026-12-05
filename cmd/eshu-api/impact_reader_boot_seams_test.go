// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Impact reader runtime seams (epic eshu-hq/eshu-api#69 L5 head):
// the memoized source, the ten-term primary-line budget (this
// lane opens tenth, so it validates its ten-term prefix), the probe
// policy and its closed reasons, the telemetry reuse order, and
// the boot refusals. Mirrors the status reader suites
// (status_reader_boot_seams_test.go).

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
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/impactread"
)

// errImpactSeamBoom is the fixed seam failure the boot-refusal legs feed.
var errImpactSeamBoom = errors.New("impact seam refused")

// impactProbeCalls counts probe calls and answers a fixed report.
type impactProbeCalls struct {
	calls  atomic.Int32
	report impactread.Report
	err    error
}

func (c *impactProbeCalls) probe(context.Context, *sql.DB) (impactread.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

// impactReaderDSN never resolves: the pool never dials at boot.
const impactReaderDSN = "postgres://impact_role:pw@127.0.0.1:1/eshu?sslmode=disable"

func impactReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{impactread.DSNEnv: impactReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestImpactReaderRuntime builds an impact-reader runtime over a
// fresh boot with a compatible probe; opens counts the pool opens.
func newTestImpactReaderRuntime(t *testing.T, getenv func(string) string) (*impactReaderRuntime, *boot, *bytes.Buffer, *impactProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newImpactReaderRuntime(b, srv, getenv, log)
	calls := &impactProbeCalls{report: impactread.Report{Verdict: impactread.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg impactread.Config, opts impactread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// TestImpactReaderRuntimeDefaultsNilLog pins the logger default: a
// nil log still wires the production seams and the pool opens.
func TestImpactReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newImpactReaderRuntime(b, srv, impactReaderEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.probe == nil || rt.open == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production probe, open, and telemetry seams")
	}
	rt.probe = (&impactProbeCalls{report: impactread.Report{Verdict: impactread.VerdictCompatible}}).probe
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
}

func TestImpactReaderSourceWiresThePool(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestImpactReaderRuntime(t, impactReaderEnv(nil))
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
	if got := strings.Join(closerNames(b), ","); got != impactReadPoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"impact reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"msg":"impact schema probe passed"`,
		`"role":"impact reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_db_pool_max_open_connections{|pool="impact_read"`:                        2,
		`eshu_api_db_pool_connect_failures_total{|pool="impact_read",reason="not_primary"`: 0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Fatalf("GET /metrics %s%s = %d, want %d", name, label, got, want)
		}
	}
}

func TestImpactReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, calls, opens := newTestImpactReaderRuntime(t, impactReaderEnv(map[string]string{impactread.DSNEnv: ""}))
	reader, missing, err := rt.source()
	if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], impactread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN", reader, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 || len(b.closers()) != 0 || rt.db != nil {
		t.Fatalf("an absent DSN probed %d, opened %d, recorded %v, db %v", calls.calls.Load(), opens.Load(), closerNames(b), rt.db)
	}
}

func TestImpactReaderSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env                           map[string]string
		writer, delta, collector      int
		supply, suppression, codeFlow int
		codeContent, status           int
		want                          string
	}{
		"max without dsn":   {map[string]string{impactread.DSNEnv: "", impactread.MaxConnsEnv: "4"}, 0, 0, 0, 0, 0, 0, 0, 0, impactread.MaxConnsEnv},
		"reader over share": {map[string]string{impactread.MaxConnsEnv: "125"}, 0, 0, 0, 0, 0, 0, 0, 0, "+ impact reader 125"},
		"joint over share":  {map[string]string{impactread.MaxConnsEnv: "8"}, 111, 0, 4, 2, 2, 2, 0, 2, "auth 0 + adminwrite 111 + delta-union reader 0 + collector-failure reader 4 + supply-chain reader 2 + supply-chain suppression writer 2 + code-flow reader 2 + code-content reader 0 + status reader 2 + impact reader 8"},
		// Without the status term this sum is exactly the 124 share;
		// its 2 connections tip the ten-term sum over.
		"status tips the sum": {map[string]string{impactread.MaxConnsEnv: "4"}, 109, 3, 2, 2, 2, 2, 0, 2, "+ code-content reader 0 + status reader 2 + impact reader 4"},
		// Without the code-content term this sum is exactly the 124
		// share; its 2 connections tip the ten-term sum over.
		"code-content tips the sum": {map[string]string{impactread.MaxConnsEnv: "4"}, 107, 3, 2, 2, 2, 2, 2, 2, "+ code-flow reader 2 + code-content reader 2 + status reader 2 + impact reader 4"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, opens := newTestImpactReaderRuntime(t, impactReaderEnv(tc.env))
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
			_, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

// TestImpactReaderTenTermBoundary pins the ten-term primary-line
// prefix at the share: 0 + 107 + 3 + 2 + 2 + 2 + 2 + 0 + 2 + 4 = 124
// still wires the pool (the auth library and code-content lanes
// opened nothing here).
func TestImpactReaderTenTermBoundary(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestImpactReaderRuntime(t, impactReaderEnv(map[string]string{impactread.MaxConnsEnv: "4"}))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 107}
	b.deltaUnionPerReplicaConns = 3
	b.collectorFailureReader = &collectorFailureReaderRuntime{db: statusFakePool(t, 2)}
	b.supplyChainReader = &supplyChainReaderRuntime{db: statusFakePool(t, 2)}
	b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{db: statusFakePool(t, 2)}
	b.codeFlowReader = &codeFlowReaderRuntime{db: statusFakePool(t, 2)}
	b.statusReader = &statusReaderRuntime{db: statusFakePool(t, 2)}
	if reader, missing, err := rt.source(); err != nil || reader == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want the ten-term sum of 124 to pass", reader, missing, err)
	}
}

func TestImpactReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		report impactread.Report
		err    error
		want   string
		log    string
	}{
		"incompatible": {impactread.Report{Verdict: impactread.VerdictIncompatible, Missing: []string{"content_entities.source_cache"}}, nil, "incompatible (missing: content_entities.source_cache)", `"verdict":"incompatible"`},
		"absent":       {impactread.Report{Verdict: impactread.VerdictAbsent, Missing: []string{"table content_entities"}}, nil, "absent (missing: table content_entities)", `"verdict":"absent"`},
		"timeout":      {impactread.Report{}, context.DeadlineExceeded, "reason=timeout", `"reason":"timeout"`},
		"failed":       {impactread.Report{}, errors.New("dial refused"), "reason=failed", `"reason":"failed"`},
		"connect":      {impactread.Report{}, fmt.Errorf("probe: %w", reasonErr{"not_primary"}), "reason=connect_not_primary", `"reason":"connect_not_primary"`},
		"canceled":     {impactread.Report{}, context.Canceled, "reason=canceled", `"reason":"canceled"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, logs, _, _ := newTestImpactReaderRuntime(t, impactReaderEnv(nil))
			rt.probe = (&impactProbeCalls{report: tc.report, err: tc.err}).probe
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
			if !strings.Contains(logs.String(), tc.log) {
				t.Fatalf("logs lack %s:\n%s", tc.log, logs.String())
			}
			if rt.db == nil || !strings.Contains(strings.Join(closerNames(b), ","), impactReadPoolCloser) {
				t.Fatal("the pool must still open and record its closer on a failed probe")
			}
		})
	}
}

// TestImpactReaderReusesBootTelemetry pins the telemetry order:
// every predecessor lane's providers are reused before the impact
// lane builds its own, and reuse records no telemetry closer.
func TestImpactReaderReusesBootTelemetry(t *testing.T) {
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
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestImpactReaderRuntime(t, impactReaderEnv(nil))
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

func TestImpactReaderBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("telemetry", func(t *testing.T) {
		t.Parallel()
		rt, _, _, _, opens := newTestImpactReaderRuntime(t, impactReaderEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errImpactSeamBoom }
		_, _, err := rt.source()
		if !errors.Is(err, errImpactSeamBoom) || !strings.Contains(err.Error(), "otel providers") || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want the wrapped telemetry error before any open", err, opens.Load())
		}
	})

	t.Run("open", func(t *testing.T) {
		t.Parallel()
		rt, _, _, _, _ := newTestImpactReaderRuntime(t, impactReaderEnv(nil))
		rt.open = func(impactread.Config, impactread.OpenOptions) (*sql.DB, error) { return nil, errImpactSeamBoom }
		if _, _, err := rt.source(); !errors.Is(err, errImpactSeamBoom) {
			t.Fatalf("err = %v, want the open error", err)
		}
	})

	t.Run("connect failures registered twice", func(t *testing.T) {
		t.Parallel()
		rt, b, _, _, opens := newTestImpactReaderRuntime(t, impactReaderEnv(nil))
		tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		if _, err := tel.providers.RegisterConnectFailures(impactread.PoolName, impactread.ConnectReasons()); err != nil {
			t.Fatal(err)
		}
		b.adminMutation = &adminMutationRuntime{tel: tel}
		if _, _, err := rt.source(); err == nil || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want a duplicate registration to refuse before any open", err, opens.Load())
		}
	})

	t.Run("db stats registered twice", func(t *testing.T) {
		t.Parallel()
		rt, b, _, _, _ := newTestImpactReaderRuntime(t, impactReaderEnv(nil))
		tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		cfg, err := impactread.LoadConfig(impactReaderEnv(nil))
		if err != nil {
			t.Fatal(err)
		}
		db, err := impactread.Open(cfg, impactread.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := tel.providers.RegisterDBStats(impactread.PoolName, db); err != nil {
			t.Fatal(err)
		}
		b.adminMutation = &adminMutationRuntime{tel: tel}
		if _, _, err := rt.source(); err == nil {
			t.Fatal("a duplicate db-stats registration must refuse the boot")
		}
	})
}

func TestStatusReaderPerReplicaConns(t *testing.T) {
	t.Parallel()

	if got := statusReaderPerReplicaConns(nil); got != 0 {
		t.Fatalf("nil boot = %d, want 0", got)
	}
	if got := statusReaderPerReplicaConns(&boot{}); got != 0 {
		t.Fatalf("no status runtime = %d, want 0", got)
	}
	if got := statusReaderPerReplicaConns(&boot{statusReader: &statusReaderRuntime{}}); got != 0 {
		t.Fatalf("no pool = %d, want 0", got)
	}
	b := &boot{statusReader: &statusReaderRuntime{db: statusFakePool(t, 7)}}
	if got := statusReaderPerReplicaConns(b); got != 7 {
		t.Fatalf("pool ceiling = %d, want 7", got)
	}
}

// countingImpactSource is a fake impactReaderSource for lane-reader tests.
type countingImpactSource struct {
	reader  *impactReader
	missing []string
	err     error
}

func (s *countingImpactSource) source() (*impactReader, []string, error) {
	return s.reader, s.missing, s.err
}

func TestImpactLaneReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	for name, tc := range map[string]struct {
		source     impactReaderSource
		wantMiss   string
		wantErr    error
		wantReader bool
	}{
		"nil source":          {nil, "impact reader (no source in this build)", nil, false},
		"source returns none": {(&countingImpactSource{}).source, "impact reader (source returned none)", nil, false},
		"reader without pool": {(&countingImpactSource{reader: &impactReader{}}).source, "impact reader (source returned none)", nil, true},
		"source error":        {(&countingImpactSource{err: errImpactSeamBoom}).source, "", errImpactSeamBoom, false},
		"missing passes":      {(&countingImpactSource{missing: []string{"reader pool (x)"}}).source, "reader pool (x)", nil, false},
		"ready":               {(&countingImpactSource{reader: &impactReader{DB: pool}}).source, "", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reader, missing, err := impactLaneReader(tc.source)
			if !errors.Is(err, tc.wantErr) || (reader != nil) != tc.wantReader {
				t.Fatalf("impactLaneReader = (%v, %v, %v), want reader=%v err=%v", reader, missing, err, tc.wantReader, tc.wantErr)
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
