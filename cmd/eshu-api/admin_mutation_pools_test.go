// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

const (
	retireOp       = api.AdminMutationWorkflowRetireUnclaimed
	unreachableDSN = "postgres://%s:pw@127.0.0.1:1/eshu?sslmode=disable"
)

// laneEnv is a writer and audit environment for the retire lane. Open
// never dials, so the unreachable host is never contacted.
func laneEnv(extra map[string]string) func(string) string {
	vars := map[string]string{
		adminwrite.WorkflowRetireUnclaimed.DSNEnv(): strings.Replace(unreachableDSN, "%s", "retire_role", 1),
		adminwrite.AuditDSNEnv:                      strings.Replace(unreachableDSN, "%s", "audit_role", 1),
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

// newTestRuntime builds a runtime over a fresh boot and server, with the
// real seams unless a test replaces one.
func newTestRuntime(t *testing.T, getenv func(string) string) (*adminMutationRuntime, *boot, *bytes.Buffer) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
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

// TestAdminMutationPrepareOpensPoolsWithLaneTelemetry pins the flag-ON
// path with the auth compute flag off: both pools open lazily, the lane
// builds its own OTEL providers, closers close telemetry first, and the
// pools publish their stats under the closed labels on GET /metrics.
func TestAdminMutationPrepareOpensPoolsWithLaneTelemetry(t *testing.T) {
	t.Parallel()

	rt, b, logs := newTestRuntime(t, laneEnv(nil))
	if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if b.adminMutation != rt || rt.pools == nil || rt.tel == nil || rt.instruments() == nil {
		t.Fatalf("runtime not recorded: boot=%p rt=%p pools=%v tel=%v", b.adminMutation, rt, rt.pools, rt.tel)
	}
	if got := strings.Join(closerNames(b), ","); got != otelProvidersCloser+","+adminMutationPoolsCloser {
		t.Fatalf("closers = %s, want telemetry before the pools", got)
	}
	db, missing := rt.writer(retireOp)
	if db == nil || len(missing) != 0 {
		t.Fatalf("writer = %v %v, want the retire pool", db, missing)
	}
	var metrics bytes.Buffer
	rt.tel.writeMetrics(&metrics)
	for _, label := range []string{`pool="admin_mutation_workflow_retire_unclaimed"`, `pool="admin_mutation_audit"`} {
		if !strings.Contains(metrics.String(), label) {
			t.Fatalf("metrics lack %s:\n%s", label, metrics.String())
		}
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
	if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if rt.tel != tel || rt.instruments() != tel.instruments {
		t.Fatal("the lane must reuse the library telemetry")
	}
	if got := strings.Join(closerNames(b), ","); got != otelProvidersCloser+","+adminMutationPoolsCloser {
		t.Fatalf("closers = %s, want the library telemetry then the pools, no second providers closer", got)
	}
}

// TestAdminMutationPrepareRefusals pins the refusing paths: invalid
// config, the joint primary line, an open failure, a telemetry failure,
// and a stats registration clash. Each names no value.
func TestAdminMutationPrepareRefusals(t *testing.T) {
	t.Parallel()

	authDemand := func(t *testing.T, b *boot) {
		cfg, err := authwrite.LoadConfig(func(k string) string {
			return map[string]string{
				authwrite.SessionDSNEnv: strings.Replace(unreachableDSN, "%s", "auth_session", 1), authwrite.SessionMaxConnsEnv: "61",
				authwrite.AuditDSNEnv: strings.Replace(unreachableDSN, "%s", "auth_audit", 1), authwrite.AuditMaxConnsEnv: "61",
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
	cases := []struct {
		name    string
		env     map[string]string
		setup   func(*testing.T, *boot, *adminMutationRuntime)
		want    string
		opened  bool
		unknown bool
	}{
		{name: "max conns without dsn", env: map[string]string{adminwrite.AuditDSNEnv: "", adminwrite.AuditMaxConnsEnv: "3"}, want: adminwrite.AuditMaxConnsEnv},
		{name: "joint primary line", setup: func(t *testing.T, b *boot, _ *adminMutationRuntime) { authDemand(t, b) }, want: "primary-line pool budget (auth 122 + adminwrite 4"},
		{name: "open failure", setup: func(_ *testing.T, _ *boot, rt *adminMutationRuntime) {
			rt.openPools = func(adminwrite.Config, ...adminwrite.OpenOption) (*adminwrite.Pools, error) {
				return nil, errors.New("open refused")
			}
		}, want: "open refused"},
		{name: "telemetry failure", setup: func(_ *testing.T, _ *boot, rt *adminMutationRuntime) {
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errors.New("otel refused") }
		}, want: "otel refused", opened: true},
		{name: "stats label clash", setup: func(t *testing.T, b *boot, _ *adminMutationRuntime) {
			tel, err := buildTelemetry(func(string) string { return "" }, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			if err := tel.providers.RegisterDBStats(adminMutationAuditPoolLabel, &sql.DB{}); err != nil {
				t.Fatal(err)
			}
			b.libraryAuth = &libraryAuth{telemetry: tel}
		}, want: adminMutationAuditPoolLabel, opened: true},
		{name: "op outside the writer family", unknown: true, want: "no writer pool family"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt, b, _ := newTestRuntime(t, laneEnv(tc.env))
			if tc.setup != nil {
				tc.setup(t, b, rt)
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
			hasPools := strings.Contains(strings.Join(closerNames(b), ","), adminMutationPoolsCloser)
			if hasPools != tc.opened {
				t.Fatalf("pools closer recorded = %v, want %v (closers recorded before the error check)", hasPools, tc.opened)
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
	if _, missing := rt.writer(retireOp); len(missing) != 1 || !strings.Contains(missing[0], adminwrite.WorkflowRetireUnclaimed.DSNEnv()) {
		t.Fatalf("writer missing = %v, want the DSN variable named", missing)
	}
	if appender, missing := rt.auditAppender(); appender != nil || len(missing) != 1 || !strings.Contains(missing[0], adminwrite.AuditDSNEnv) {
		t.Fatalf("audit = %v %v, want the audit DSN variable named", appender, missing)
	}
}

// TestAdminMutationPrepareWriterMissingOpensNothing pins that an ON lane
// with the audit DSN set but no writer DSN opens no pool and builds no
// telemetry: a pool never opens for a lane that cannot serve. The wirer
// still names the missing writer piece, and the configured-pools log line
// still tells the operator why, without a DSN.
func TestAdminMutationPrepareWriterMissingOpensNothing(t *testing.T) {
	t.Parallel()

	rt, b, logs := newTestRuntime(t, laneEnv(map[string]string{adminwrite.WorkflowRetireUnclaimed.DSNEnv(): ""}))
	opened, built := 0, 0
	rt.openPools = func(adminwrite.Config, ...adminwrite.OpenOption) (*adminwrite.Pools, error) {
		opened++
		return nil, errors.New("must not open")
	}
	rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		built++
		return nil, errors.New("must not build")
	}
	if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if opened != 0 || built != 0 {
		t.Fatalf("opened %d pools, built %d telemetry, want none of either", opened, built)
	}
	if b.adminMutation != nil || rt.pools != nil || rt.tel != nil || len(b.closers()) != 0 || rt.instruments() != nil {
		t.Fatalf("nothing should open: boot=%v closers=%v", b.adminMutation, closerNames(b))
	}
	if _, missing := rt.writer(retireOp); len(missing) != 1 || !strings.Contains(missing[0], adminwrite.WorkflowRetireUnclaimed.DSNEnv()) {
		t.Fatalf("writer missing = %v, want the DSN variable named", missing)
	}
	out := logs.String()
	for _, want := range []string{"admin mutation pools configured", `"missing":["workflow_retire_unclaimed"]`, `"audit":true`, `"opens_pools":false`} {
		if !strings.Contains(out, want) {
			t.Fatalf("log should report the unconfigured lane, missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, "pw@") {
		t.Fatalf("log leaks a DSN: %q", out)
	}
}

// TestAdminMutationAuditAppender pins the audit piece: probed once and
// memoized, a failed probe or a store without an append surface is a
// missing piece, and a pass yields a working appender.
func TestAdminMutationAuditAppender(t *testing.T) {
	t.Parallel()

	compatible := coreserve.AdminMutationSchemaReport{LedgerRead: true}
	cases := []struct {
		name        string
		probe       adminMutationProbeFunc
		noStore     bool
		noAppender  bool
		wantMissing string
	}{
		{name: "pass", probe: fixedProbe(compatible, nil)},
		{name: "probe incompatible", probe: fixedProbe(coreserve.AdminMutationSchemaReport{}, nil), wantMissing: "schema probe for the audit role: incompatible"},
		{name: "no store", probe: fixedProbe(compatible, nil), noStore: true, wantMissing: "governance audit appender"},
		{name: "no append surface", probe: fixedProbe(compatible, nil), noAppender: true, wantMissing: "governance audit appender"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt, _, _ := newTestRuntime(t, laneEnv(nil))
			probes := 0
			rt.probe = func(ctx context.Context, db *sql.DB, grants []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
				probes++
				if len(grants) != len(coreserve.GovernanceAuditAppendGrants()) {
					t.Errorf("audit probe got %d grant rows, want the audit manifest", len(grants))
				}
				return tc.probe(ctx, db, grants)
			}
			if tc.noStore {
				rt.newAuditStore = func(*sql.DB, *coreserve.Instruments, *slog.Logger) coreserve.GovernanceAuditSummaryReader { return nil }
			}
			if tc.noAppender {
				rt.newAuditAppender = func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender { return nil }
			}
			if err := rt.prepare([]api.AdminMutationOp{retireOp}); err != nil {
				t.Fatalf("prepare: %v", err)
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
			if probes != 1 {
				t.Fatalf("audit probed %d times, want once (memoized)", probes)
			}
		})
	}
}

// TestAdminMutationOperationNamesAgree pins the one string that keys the
// lane flag, the writer pool family, and core's manifest and route.
func TestAdminMutationOperationNamesAgree(t *testing.T) {
	t.Parallel()

	manifest, ok := adminMutationManifest(coreserve.AdminMutationWorkflowRetireUnclaimed)
	if !ok {
		t.Fatal("coreserve lists no workflow_retire_unclaimed operation")
	}
	if string(retireOp) != string(adminwrite.WorkflowRetireUnclaimed) || string(retireOp) != string(manifest.ID) {
		t.Fatalf("names differ: api %q adminwrite %q coreserve %q", retireOp, adminwrite.WorkflowRetireUnclaimed, manifest.ID)
	}
	if manifest.Method != "POST" || manifest.Path != "/api/v0/admin/workflow-retire-unclaimed" || !manifest.Audits {
		t.Fatalf("manifest route = %s %s audits=%v", manifest.Method, manifest.Path, manifest.Audits)
	}
	if _, ok := adminMutationManifest("not_an_op"); ok {
		t.Fatal("an unknown id must have no manifest")
	}
	for _, op := range api.AdminMutationOps() {
		if !adminwrite.Operation(op).Valid() {
			t.Fatalf("api op %s has no adminwrite pool family", op)
		}
	}
	// Pinned go/coreserve v0.9.24 (eshu-hq/eshu-api#878) lists the same
	// twelve operations in the same order as the host and the writer
	// families: the 11th row is repository_retirements, wired by
	// eshu-hq/eshu-api#333, and the 12th is scope_retirements, wired by
	// eshu-hq/eshu-api#878, not here.
	registry := coreserve.AdminMutationOperations()
	if len(registry) != 12 {
		t.Fatalf("coreserve registry has %d rows, want 12 (v0.9.24)", len(registry))
	}
	hostOps := api.AdminMutationOps()
	writerOps := adminwrite.Operations()
	if len(hostOps) != len(registry) || len(writerOps) != len(registry) {
		t.Fatalf("op counts differ: coreserve %d host %d adminwrite %d", len(registry), len(hostOps), len(writerOps))
	}
	for i, row := range registry {
		if string(row.ID) != string(hostOps[i]) || string(row.ID) != string(writerOps[i]) {
			t.Fatalf("row %d differs: coreserve %q host %q adminwrite %q", i, row.ID, hostOps[i], writerOps[i])
		}
	}
	retirements, ok := adminMutationManifest(coreserve.AdminMutationRepositoryRetirements)
	if !ok {
		t.Fatal("coreserve lists no repository_retirements operation")
	}
	if retirements.Method != "POST" || retirements.Path != "/api/v0/admin/repository-retirements" || !retirements.Audits {
		t.Fatalf("retirements manifest route = %s %s audits=%v", retirements.Method, retirements.Path, retirements.Audits)
	}
	if len(retirements.Grants) != 105 {
		t.Fatalf("retirements manifest has %d grants, want 105", len(retirements.Grants))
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
