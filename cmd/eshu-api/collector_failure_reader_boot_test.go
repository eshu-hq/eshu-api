// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// readerDSN never resolves: the pool never dials at boot.
const readerDSN = "postgres://reader_role:pw@127.0.0.1:1/eshu?sslmode=disable"

// readerEnv is a reader environment with extra overrides.
func readerEnv(extra map[string]string) func(string) string {
	vars := map[string]string{failureread.DSNEnv: readerDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// readerProbeCalls wraps probe and counts calls and the grants seen.
type readerProbeCalls struct {
	calls  atomic.Int32
	grants []coreserve.AdminMutationGrant
}

func (c *readerProbeCalls) wrap(probe adminMutationProbeFunc) adminMutationProbeFunc {
	return func(ctx context.Context, db *sql.DB, grants []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
		c.calls.Add(1)
		c.grants = grants
		return probe(ctx, db, grants)
	}
}

var compatibleReport = coreserve.AdminMutationSchemaReport{LedgerRead: true, MigrationsExpected: 398}

// newTestReaderRuntime builds a reader runtime over a fresh boot with a
// compatible probe; opens counts the pool opens.
func newTestReaderRuntime(t *testing.T, getenv func(string) string) (*collectorFailureReaderRuntime, *boot, *bytes.Buffer, *readerProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newCollectorFailureReaderRuntime(b, srv, getenv, log)
	calls := &readerProbeCalls{}
	rt.probe = calls.wrap(fixedProbe(compatibleReport, nil))
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg failureread.Config, opts failureread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

func TestCollectorFailureReaderSourceWiresTheStore(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestReaderRuntime(t, readerEnv(nil))
	store, missing, err := rt.source()
	if err != nil || len(missing) != 0 || store == nil {
		t.Fatalf("source = (%v, %v, %v), want a store", store, missing, err)
	}
	again, _, _ := rt.source()
	if again != store || calls.calls.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("second source = %p (first %p), probes %d, opens %d: want one memoized build", again, store, calls.calls.Load(), opens.Load())
	}
	if !reflect.DeepEqual(calls.grants, coreserve.CollectorFailureReadGrants()) {
		t.Fatalf("probe grants = %+v, want CollectorFailureReadGrants", calls.grants)
	}
	if got := strings.Join(closerNames(b), ","); got != collectorFailureReadPoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"collector-failure reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"role":"collector_failure reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_api_db_pool_max_open_connections{|pool="collector_failure_read"`:                        2,
		`eshu_api_db_pool_connect_failures_total{|pool="collector_failure_read",reason="not_primary"`: 0,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Fatalf("GET /metrics %s%s = %d, want %d", name, label, got, want)
		}
	}
}

func TestCollectorFailureReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, calls, opens := newTestReaderRuntime(t, readerEnv(map[string]string{failureread.DSNEnv: ""}))
	store, missing, err := rt.source()
	if err != nil || store != nil || len(missing) != 1 || !strings.Contains(missing[0], failureread.DSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN", store, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 || len(b.closers()) != 0 {
		t.Fatalf("an absent DSN probed %d, opened %d, recorded %v", calls.calls.Load(), opens.Load(), closerNames(b))
	}
}

func TestCollectorFailureReaderSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env    map[string]string
		writer int
		delta  int
		want   string
	}{
		"max without dsn":   {map[string]string{failureread.DSNEnv: "", failureread.MaxConnsEnv: "4"}, 0, 0, failureread.MaxConnsEnv},
		"reader over share": {map[string]string{failureread.MaxConnsEnv: "125"}, 0, 0, "auth 0 + adminwrite 0 + delta-union reader 0 + collector-failure reader 125"},
		"joint over share":  {map[string]string{failureread.MaxConnsEnv: "15"}, 110, 0, "auth 0 + adminwrite 110 + delta-union reader 0 + collector-failure reader 15"},
		// The delta-union reader demand joins the sum: 110 + 14 passed at
		// three terms (124) and now refuses at four (127).
		"delta tips the sum": {map[string]string{failureread.MaxConnsEnv: "14"}, 110, 3, "auth 0 + adminwrite 110 + delta-union reader 3 + collector-failure reader 14"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, opens := newTestReaderRuntime(t, readerEnv(tc.env))
			if tc.writer > 0 {
				b.adminMutation = &adminMutationRuntime{perReplicaConns: tc.writer}
			}
			b.deltaUnionPerReplicaConns = tc.delta
			_, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

// TestCollectorFailureReaderFourTermBoundary pins the joint share with
// the delta-union reader open: 117 + 3 + 4 = 124 still wires the store,
// one more connection refuses.
func TestCollectorFailureReaderFourTermBoundary(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestReaderRuntime(t, readerEnv(map[string]string{failureread.MaxConnsEnv: "4"}))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 117}
	b.deltaUnionPerReplicaConns = 3
	if store, missing, err := rt.source(); err != nil || store == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want 117 + 3 + 4 = 124 to pass", store, missing, err)
	}
}

func TestCollectorFailureReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()

	unknown := coreserve.AdminMutationSchemaReport{
		LedgerRead: true, MigrationsUnrecognized: 1,
		Findings: []coreserve.AdminMutationSchemaFinding{{Kind: coreserve.AdminMutationFindingMigrationUnrecognized}},
	}
	incompatible := coreserve.AdminMutationSchemaReport{
		LedgerRead: true,
		Findings:   []coreserve.AdminMutationSchemaFinding{{Kind: coreserve.AdminMutationFindingPrivilegeMissing}},
	}
	for name, tc := range map[string]struct {
		probe adminMutationProbeFunc
		want  string
	}{
		"unknown":             {fixedProbe(unknown, nil), "unknown"},
		"incompatible":        {fixedProbe(incompatible, nil), "incompatible"},
		"input refused":       {fixedProbe(coreserve.AdminMutationSchemaReport{}, fmt.Errorf("x: %w", coreserve.ErrAdminMutationSchemaProbeInput)), "reason=input"},
		"timeout":             {fixedProbe(coreserve.AdminMutationSchemaReport{}, context.DeadlineExceeded), "reason=timeout"},
		"connect not primary": {fixedProbe(coreserve.AdminMutationSchemaReport{}, fmt.Errorf("probe: %w", reasonErr{"not_primary"})), "reason=connect_not_primary"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, _ := newTestReaderRuntime(t, readerEnv(nil))
			rt.probe = tc.probe
			store, missing, err := rt.source()
			if err != nil || store != nil || len(missing) != 1 || !strings.Contains(missing[0], "collector_failure reader role: ") || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing probe piece naming %q", store, missing, err, tc.want)
			}
			if got := strings.Join(closerNames(b), ","); !strings.Contains(got, collectorFailureReadPoolCloser) {
				t.Fatalf("closers = %s, want the opened pool recorded for the drain", got)
			}
		})
	}
}

func TestCollectorFailureReaderNeverAttachesANilReader(t *testing.T) {
	t.Parallel()

	rt, _, _, _, _ := newTestReaderRuntime(t, readerEnv(nil))
	rt.newReader = func(*sql.DB) apilibadmin.TerminalFailureReadStore { return nil }
	store, missing, err := rt.source()
	if err != nil || store != nil || len(missing) != 1 || !strings.Contains(missing[0], "collector-failure reader") {
		t.Fatalf("source = (%v, %v, %v), want the missing reader", store, missing, err)
	}
}

func TestCollectorFailureReaderBootFailures(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")
	t.Run("telemetry", func(t *testing.T) {
		t.Parallel()
		rt, _, _, _, opens := newTestReaderRuntime(t, readerEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, boom }
		if _, _, err := rt.source(); !errors.Is(err, boom) || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want the telemetry error before any open", err, opens.Load())
		}
	})
	t.Run("open", func(t *testing.T) {
		t.Parallel()
		rt, _, _, _, _ := newTestReaderRuntime(t, readerEnv(nil))
		rt.open = func(failureread.Config, failureread.OpenOptions) (*sql.DB, error) { return nil, boom }
		if _, _, err := rt.source(); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want the open error", err)
		}
	})
	for name, register := range map[string]func(*telemetry) error{
		"connect failures registered twice": func(tel *telemetry) error {
			_, err := tel.providers.RegisterConnectFailures(failureread.PoolName, failureread.ConnectReasons())
			return err
		},
		"db stats registered twice": func(tel *telemetry) error {
			cfg, err := failureread.LoadConfig(readerEnv(nil))
			if err != nil {
				return err
			}
			db, err := failureread.Open(cfg, failureread.OpenOptions{})
			if err != nil {
				return err
			}
			t.Cleanup(func() { _ = db.Close() })
			return tel.providers.RegisterDBStats(failureread.PoolName, db)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, _ := newTestReaderRuntime(t, readerEnv(nil))
			tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { tel.shutdown(context.Background()) })
			if err := register(tel); err != nil {
				t.Fatal(err)
			}
			b.adminMutation = &adminMutationRuntime{tel: tel}
			if _, _, err := rt.source(); err == nil {
				t.Fatal("a duplicate registration must refuse the boot")
			}
		})
	}
}

// TestCollectorFailureReaderReusesBootTelemetry pins the telemetry order:
// the auth library's providers, else the mutation runtime's; reuse records
// no telemetry closer of its own.
func TestCollectorFailureReaderReusesBootTelemetry(t *testing.T) {
	t.Parallel()

	for name, attach := range map[string]func(*boot, *telemetry){
		"auth library":     func(b *boot, tel *telemetry) { b.libraryAuth = &libraryAuth{telemetry: tel} },
		"mutation runtime": func(b *boot, tel *telemetry) { b.adminMutation = &adminMutationRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _, _ := newTestReaderRuntime(t, readerEnv(nil))
			tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { tel.shutdown(context.Background()) })
			attach(b, tel)
			built := false
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
				built = true
				return nil, errors.New("must not build")
			}
			if store, missing, err := rt.source(); err != nil || store == nil || len(missing) != 0 || built {
				t.Fatalf("source = (%v, %v, %v), built %v: want reuse", store, missing, err, built)
			}
			for _, c := range b.pools {
				if c.name == otelProvidersCloser {
					t.Fatal("reused telemetry must not record its own closer")
				}
			}
			var out bytes.Buffer
			tel.writeMetrics(&out)
			if !strings.Contains(out.String(), `pool="collector_failure_read"`) {
				t.Fatal("the reader pool gauges must register on the reused providers")
			}
		})
	}
}

// TestBuildCollectorFailureLanesShareOneReader pins the boot wiring: with
// both flags on, build() opens the reader pool once, a probe that cannot
// connect leaves both lanes unconfigured (one error line each, the local
// 503, no forward), and the pool is on the drain list.
func TestBuildCollectorFailureLanesShareOneReader(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, map[string]string{
		api.CollectorFailuresQueryComputeEnvVar: "true",
		api.CollectorAcksQueryComputeEnvVar:     "true",
		failureread.DSNEnv:                      readerDSN,
		failureread.MaxConnsEnv:                 "",
		"ESHU_API_ADMIN_READ_DSN":               "",
		"ESHU_API_AUTH_COMPUTE":                 "",
	})
	if n := strings.Count(logs.String(), `"msg":"collector-failure reader pool configured"`); n != 1 {
		t.Fatalf("reader pool configured %d times, want once:\n%s", n, logs.String())
	}
	for _, line := range []string{
		`"msg":"collector-failures compute is on but the lane is unconfigured"`,
		`"msg":"collector-acks compute is on but the lane is unconfigured"`,
	} {
		if strings.Count(logs.String(), line) != 1 || !strings.Contains(logs.String(), "schema probe for the collector_failure reader role: failed") {
			t.Fatalf("logs lack one %s naming the failed probe:\n%s", line, logs.String())
		}
	}
	if !strings.Contains(strings.Join(closerNames(b), ","), collectorFailureReadPoolCloser) {
		t.Fatalf("closers = %v, want the reader pool", closerNames(b))
	}
	for _, path := range []string{"/api/v0/admin/collector-failures/query", "/api/v0/admin/collector-failures/acknowledgements/query"} {
		if code, body := retirePost(b.handler, path, "key", `{"collector_kind":"jira","instance_id":"i"}`); code != http.StatusServiceUnavailable ||
			!strings.Contains(body, "collector terminal failure acknowledgement is not configured") {
			t.Fatalf("%s = %d %s, want the not-configured 503", path, code, body)
		}
	}
}

// TestBuildRefusesInvalidReaderConfiguration pins the boot refusal: an ON
// lane with a ceiling but no reader DSN refuses build() and opens nothing.
func TestBuildRefusesInvalidReaderConfiguration(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	_, _, err := tryBootRetireLane(t, core.URL, map[string]string{
		api.CollectorAcksQueryComputeEnvVar:     "true",
		api.CollectorFailuresQueryComputeEnvVar: "",
		failureread.DSNEnv:                      "",
		failureread.MaxConnsEnv:                 "4",
		"ESHU_API_ADMIN_READ_DSN":               "",
		"ESHU_API_AUTH_COMPUTE":                 "",
	})
	if err == nil || !strings.Contains(err.Error(), failureread.MaxConnsEnv) || !strings.Contains(err.Error(), api.CollectorAcksQueryComputeEnvVar) {
		t.Fatalf("build() = %v, want the reader configuration refusal naming the flag", err)
	}
}

func TestNewCollectorFailureReaderRuntimeDefaultsTheLogger(t *testing.T) {
	t.Parallel()

	if rt := newCollectorFailureReaderRuntime(&boot{}, nil, bootEnv(nil), nil); rt.log == nil || rt.probe == nil || rt.open == nil || rt.newReader == nil {
		t.Fatalf("runtime = %+v, want the production seams and a discard logger", rt)
	}
}
