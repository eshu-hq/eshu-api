// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	"github.com/eshu-hq/eshu-api/internal/authhttp"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	retireOp       = api.AdminMutationWorkflowRetireUnclaimed
	unreachableDSN = "postgres://%s:pw@127.0.0.1:1/eshu?sslmode=disable"
)

// laneEnv is a writer and audit environment for the retire lane. Open
// never dials, so the unreachable host is never contacted.
func laneEnv(extra map[string]string) func(string) string {
	vars := map[string]string{
		pgpools.AdminWriteDSNEnv: strings.Replace(unreachableDSN, "%s", "retire_role", 1),
		pgpools.AuditWriteDSNEnv: strings.Replace(unreachableDSN, "%s", "audit_role", 1),
	}
	for k, v := range extra {
		if v == "" {
			delete(vars, k)
			continue
		}
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestRuntime builds a runtime over a fresh boot and server, with
// staged cohesive pools for the DSNs getenv sets and the real seams
// unless a test replaces one.
func newTestRuntime(t *testing.T, getenv func(string) string) (*adminMutationRuntime, *boot, *bytes.Buffer) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	stageAdminMutationPools(t, b, getenv)
	rt := newAdminMutationRuntime(b, srv, getenv, log)
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf
}

func closerNames(b *boot) []string {
	var names []string
	for _, c := range b.closers() {
		names = append(names, c.name)
	}
	return names
}

// TestAdminMutationPrepareOpensPoolsWithLaneTelemetry pins the
// configured path over staged cohesive pools (#889): prepare records
// the runtime, builds its own OTEL providers when the cohesive boot
// staged none, and the writer is the staged AdminWrite pool. Pool
// stats registration belongs to openPGPools (pgpools_boot_test).
func TestAdminMutationPrepareOpensPoolsWithLaneTelemetry(t *testing.T) {
	t.Parallel()

	rt, b, logs := newTestRuntime(t, laneEnv(nil))
	if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if b.adminMutation != rt || rt.tel == nil || rt.instruments() == nil {
		t.Fatalf("runtime not recorded: boot=%p rt=%p tel=%v", b.adminMutation, rt, rt.tel)
	}
	if got := strings.Join(closerNames(b), ","); got != otelProvidersCloser {
		t.Fatalf("closers = %s, want only the lane telemetry closer (staged pools add none)", got)
	}
	db, missing := rt.writer(retireOp)
	if db == nil || len(missing) != 0 {
		t.Fatalf("writer = %v %v, want the staged admin writer pool", db, missing)
	}
	if adminDB, miss := b.pgPools.AdminWrite(); db != adminDB || len(miss) != 0 {
		t.Fatalf("writer = %v, want b.pgPools.AdminWrite() = %v %v", db, adminDB, miss)
	}
	for _, want := range []string{`"msg":"admin mutation pools configured"`, `"audit":true`, `"per_replica_conns":4`} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs = %s, want %s", logs.String(), want)
		}
	}
	if strings.Contains(logs.String(), "pw@") {
		t.Fatalf("logs leak a DSN: %s", logs.String())
	}
}

// TestAdminMutationPrepareReusesLibraryTelemetry pins that the lane reuses
// the auth library's providers and adds no second telemetry closer.
func TestAdminMutationPrepareReusesLibraryTelemetry(t *testing.T) {
	t.Parallel()

	rt, b, _ := newTestRuntime(t, laneEnv(nil))
	tel, err := buildTelemetry(func(string) string { return "" }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	b.libraryAuth = &libraryAuth{telemetry: tel}
	rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		return nil, errors.New("must not build owned telemetry")
	}
	// b.closers() synthesizes the library telemetry's own
	// otel_providers closer; capture it before prepare so the
	// assertion below proves prepare added no closer of its own.
	before := strings.Join(closerNames(b), ",")
	if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if rt.tel != tel || rt.instruments() != tel.localInstruments {
		t.Fatal("the lane must reuse the library telemetry")
	}
	if got := strings.Join(closerNames(b), ","); got != before || got != otelProvidersCloser {
		t.Fatalf("closers = %s, want unchanged %s (only the library's own closer)", got, before)
	}
}

// TestAdminMutationPrepareRefusals pins the refusing paths left in
// prepare after the cohesive consolidation (#889): a telemetry
// failure and an op outside core's registry. Pool config, budget,
// open, and stats-registration refusals now belong to openPGPools
// and internal/pgpools. Each error names no value.
func TestAdminMutationPrepareRefusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		setup   func(*adminMutationRuntime)
		want    string
		unknown bool
	}{
		{name: "telemetry failure", setup: func(rt *adminMutationRuntime) {
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errors.New("otel refused") }
		}, want: "otel refused"},
		{name: "op outside the writer family", unknown: true, want: "no writer pool family"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt, _, _ := newTestRuntime(t, laneEnv(nil))
			if tc.setup != nil {
				tc.setup(rt)
			}
			ops := []api.AdminMutationOp{retireOp}
			if tc.unknown {
				ops = []api.AdminMutationOp{"not_an_op"}
			}
			err := rt.prepare(ops)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("prepare error = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "pw@") {
				t.Fatalf("error leaks a DSN: %v", err)
			}
		})
	}
}

// TestAdminMutationPrepareNoDSNOpensNothing pins that an ON lane with no
// writer or audit DSN opens no pool and builds no telemetry; the wirer
// then sees the missing pieces.
func TestAdminMutationPrepareNoDSNOpensNothing(t *testing.T) {
	t.Parallel()

	rt, b, _ := newTestRuntime(t, func(string) string { return "" })
	if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if b.adminMutation != nil || len(b.closers()) != 0 || rt.instruments() != nil {
		t.Fatalf("nothing should open: boot=%v closers=%v", b.adminMutation, closerNames(b))
	}
	if _, missing := rt.writer(retireOp); len(missing) != 1 || !strings.Contains(missing[0], pgpools.AdminWriteDSNEnv) {
		t.Fatalf("writer missing = %v, want the DSN variable named", missing)
	}
	if appender, missing := rt.auditAppender(); appender != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.AdminWriteDSNEnv) {
		t.Fatalf("audit = %v %v, want the admin writer DSN variable named (audit falls back to it)", appender, missing)
	}
}

// TestAdminMutationPrepareWriterMissingOpensNothing pins that an ON lane
// with the audit DSN set but no writer DSN opens no pool and builds no
// telemetry: a pool never opens for a lane that cannot serve. The wirer
// still names the missing writer piece, and the configured-pools log line
// still tells the operator why, without a DSN.
func TestAdminMutationPrepareWriterMissingOpensNothing(t *testing.T) {
	t.Parallel()

	rt, b, logs := newTestRuntime(t, laneEnv(map[string]string{pgpools.AdminWriteDSNEnv: ""}))
	built := 0
	rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		built++
		return nil, errors.New("must not build")
	}
	if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if built != 0 {
		t.Fatalf("built %d telemetry, want none", built)
	}
	if b.adminMutation != nil || rt.tel != nil || len(b.closers()) != 0 || rt.instruments() != nil {
		t.Fatalf("nothing should open: boot=%v closers=%v", b.adminMutation, closerNames(b))
	}
	if _, missing := rt.writer(retireOp); len(missing) != 1 || !strings.Contains(missing[0], pgpools.AdminWriteDSNEnv) {
		t.Fatalf("writer missing = %v, want the DSN variable named", missing)
	}
	out := logs.String()
	for _, want := range []string{"admin mutation pools configured", `"configured":false`, `"audit":true`} {
		if !strings.Contains(out, want) {
			t.Fatalf("log should report the unconfigured lane, missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, "pw@") {
		t.Fatalf("log leaks a DSN: %q", out)
	}
}

// TestAdminMutationAuditAppender pins the audit piece over the
// cohesive audit pool (#889): built once and memoized, an unready
// audit pool or a store without an append surface is a missing
// piece, and a ready pool yields a working appender.
func TestAdminMutationAuditAppender(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		probeRole   string
		noStore     bool
		noAppender  bool
		wantMissing string
		wantStores  int
	}{
		{name: "pass", wantStores: 1},
		{name: "probe incompatible", probeRole: "audit", wantMissing: "schema probe for the audit_write role: incompatible (missing: test)"},
		{name: "no store", noStore: true, wantMissing: "governance audit appender", wantStores: 1},
		{name: "no append surface", noAppender: true, wantMissing: "governance audit appender", wantStores: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt, _, _ := newTestRuntime(t, laneEnv(nil))
			stores := 0
			realStore := rt.newAuditStore
			rt.newAuditStore = func(db *sql.DB, inst *localtelemetry.Instruments, log *slog.Logger) authhttp.GovernanceAuditSummaryReader {
				stores++
				if tc.noStore {
					return nil
				}
				return realStore(db, inst, log)
			}
			if tc.noAppender {
				rt.newAuditAppender = func(authhttp.GovernanceAuditSummaryReader) authhttp.GovernanceAuditAppender { return nil }
			}
			if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
				t.Fatalf("prepare: %v", err)
			}
			if tc.probeRole != "" {
				stageAdminProbeUnready(t, rt, tc.probeRole, tc.wantMissing)
			}
			for range 2 {
				appender, missing := rt.auditAppender()
				if tc.wantMissing == "" && (appender == nil || len(missing) != 0) {
					t.Fatalf("audit = %v %v, want a working appender", appender, missing)
				}
				if tc.wantMissing != "" && (appender != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.wantMissing)) {
					t.Fatalf("audit = %v %v, want missing %q", appender, missing, tc.wantMissing)
				}
			}
			if stores != tc.wantStores {
				t.Fatalf("audit store built %d times, want %d (memoized)", stores, tc.wantStores)
			}
		})
	}
}

// TestAdminMutationOperationNamesAgree pins the one string that keys the
// lane flag, the writer pool family, and core's manifest and route.
func TestAdminMutationOperationNamesAgree(t *testing.T) {
	t.Parallel()

	manifest, ok := adminMutationManifest(adminmut.WorkflowRetireUnclaimed)
	if !ok {
		t.Fatal("coreserve lists no workflow_retire_unclaimed operation")
	}
	if string(retireOp) != string(manifest.ID) {
		t.Fatalf("names differ: api %q coreserve %q", retireOp, manifest.ID)
	}
	if manifest.Method != "POST" || manifest.Path != "/api/v0/admin/workflow-retire-unclaimed" || !manifest.Audits {
		t.Fatalf("manifest route = %s %s audits=%v", manifest.Method, manifest.Path, manifest.Audits)
	}
	if _, ok := adminMutationManifest("not_an_op"); ok {
		t.Fatal("an unknown id must have no manifest")
	}
	for _, op := range api.AdminMutationOps() {
		if _, ok := adminMutationManifest(adminmut.OperationID(op)); !ok {
			t.Fatalf("api op %s has no coreserve manifest row", op)
		}
	}
	// Pinned go/coreserve v0.9.29 (core eshu#11135/#13131) lists the same
	// thirteen operations in the same order as the host and the writer
	// families: the 11th row is repository_retirements (#333), the 12th is
	// scope_retirements (#878), and the 13th is nvd_baseline_trip_close
	// (#11135).
	registry := adminmut.Operations()
	if len(registry) != 13 {
		t.Fatalf("coreserve registry has %d rows, want 13 (v0.9.29)", len(registry))
	}
	hostOps := api.AdminMutationOps()
	if len(hostOps) != len(registry) {
		t.Fatalf("op counts differ: coreserve %d host %d", len(registry), len(hostOps))
	}
	for i, row := range registry {
		if string(row.ID) != string(hostOps[i]) {
			t.Fatalf("row %d differs: coreserve %q host %q", i, row.ID, hostOps[i])
		}
	}
	retirements, ok := adminMutationManifest(adminmut.RepositoryRetirements)
	if !ok {
		t.Fatal("coreserve lists no repository_retirements operation")
	}
	if retirements.Method != "POST" || retirements.Path != "/api/v0/admin/repository-retirements" || !retirements.Audits {
		t.Fatalf("retirements manifest route = %s %s audits=%v", retirements.Method, retirements.Path, retirements.Audits)
	}
	if len(retirements.Grants) != 17 {
		t.Fatalf("retirements manifest has %d grants, want 17", len(retirements.Grants))
	}
	if adminMutationWirers[api.AdminMutationRepositoryRetirements] == nil {
		t.Fatal("repository_retirements has no registered wirer (eshu-hq/eshu-api#333 owns it)")
	}
}

func TestAdminMutationRuntimeNilLogDiscards(t *testing.T) {
	t.Parallel()

	rt := newAdminMutationRuntime(&boot{}, api.NewServer("key"), func(string) string { return "" }, nil)
	if rt.log == nil {
		t.Fatal("a nil logger must default to a discard logger")
	}
}
