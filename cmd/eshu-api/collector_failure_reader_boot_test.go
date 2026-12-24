// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// readerDSN never resolves: the pool never dials at boot.
const readerDSN = "postgres://reader_role:pw@127.0.0.1:1/eshu?sslmode=disable"

// readerEnv is a reader environment with extra overrides.
func readerEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: readerDSN}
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
	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newCollectorFailureReaderRuntime(b, srv, getenv, log)
	calls := &readerProbeCalls{}
	opens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

func TestCollectorFailureReaderSourceWiresTheStore(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestReaderRuntime(t, readerEnv(nil))
	store, missing, err := rt.source()
	if err != nil || len(missing) != 0 || store == nil {
		t.Fatalf("source = (%v, %v, %v), want a store", store, missing, err)
	}
	again, _, _ := rt.source()
	if again != store {
		t.Fatalf("second source = %p (first %p): want one memoized build", again, store)
	}
	if got := strings.Join(closerNames(b), ","); got != otelProvidersCloser {
		t.Fatalf("closers = %s, want only the lane-owned telemetry on a staged boot", got)
	}
}

func TestCollectorFailureReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, calls, opens := newTestReaderRuntime(t, readerEnv(map[string]string{pgpools.ReadDSNEnv: ""}))
	store, missing, err := rt.source()
	if err != nil || store != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN", store, missing, err)
	}
	if calls.calls.Load() != 0 || opens.Load() != 0 || len(b.closers()) != 0 {
		t.Fatalf("an absent DSN probed %d, opened %d, recorded %v", calls.calls.Load(), opens.Load(), closerNames(b))
	}
}

// TestCollectorFailureReaderFourTermBoundary pins the joint share with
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
			stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: " + tc.want}))
			store, missing, err := rt.source()
			if err != nil || store != nil || len(missing) != 1 || !strings.Contains(missing[0], "read role: ") || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing probe piece naming %q", store, missing, err, tc.want)
			}
			if got := strings.Join(closerNames(b), ","); got != "" {
				t.Fatalf("closers = %s, want none on an unready staged boot", got)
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
		})
	}
}

// TestBuildCollectorFailureLanesShareOneReader pins the boot wiring: with
// both flags on, build() opens the reader pool once, a probe that cannot
// connect leaves both lanes unconfigured (one error line each, the local
// 503, no forward), and the pool is on the drain list.
func TestBuildCollectorFailureLanesShareOneReader(t *testing.T) {
	b, logs := bootRetireLane(t, map[string]string{
		pgpools.ReadDSNEnv:      readerDSN,
		pgpools.ReadMaxConnsEnv: "",
	})
	if n := strings.Count(logs.String(), `"msg":"pg pools configured"`); n != 1 {
		t.Fatalf("pg pools configured %d times, want once:\n%s", n, logs.String())
	}
	for _, line := range []string{
		`"msg":"collector-failures compute lane is unconfigured"`,
		`"msg":"collector-acks compute lane is unconfigured"`,
	} {
		if strings.Count(logs.String(), line) != 1 || !strings.Contains(logs.String(), "schema probe for the read role: failed") {
			t.Fatalf("logs lack one %s naming the failed probe:\n%s", line, logs.String())
		}
	}
	if !strings.Contains(strings.Join(closerNames(b), ","), pgPoolsCloser) {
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
	_, _, err := tryBootRetireLane(t, map[string]string{
		pgpools.ReadDSNEnv:      readerDSN,
		pgpools.ReadMaxConnsEnv: "many",
	})
	if err == nil || !strings.Contains(err.Error(), pgpools.ReadMaxConnsEnv) {
		t.Fatalf("build() = %v, want the reader configuration refusal naming %s", err, pgpools.ReadMaxConnsEnv)
	}
}

func TestNewCollectorFailureReaderRuntimeDefaultsTheLogger(t *testing.T) {
	t.Parallel()

	if rt := newCollectorFailureReaderRuntime(&boot{}, nil, bootEnv(nil), nil); rt.log == nil || rt.newReader == nil {
		t.Fatalf("runtime = %+v, want the production seams and a discard logger", rt)
	}
}
