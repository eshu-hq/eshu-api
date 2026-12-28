// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/bootstrapauth"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"
)

func pgEnv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

const (
	pgReadDSN  = "postgres://eshu_api_read:pw@127.0.0.1:1/eshu?sslmode=disable"
	pgAuthDSN  = "postgres://eshu_api_auth_write:pw@127.0.0.1:1/eshu?sslmode=disable"
	pgAdminDSN = "postgres://eshu_api_admin_write:pw@127.0.0.1:1/eshu?sslmode=disable"
	pgAuditDSN = "postgres://eshu_api_audit_write:pw@127.0.0.1:1/eshu?sslmode=disable"
)

// swapPGSeams stages the cohesive pool probe (and restores the pool
// constructor stubAuthPoolOpen swaps). Staged builds never serve real
// queries on the auth writer, so it also stubs the Wave 1B lifecycle
// seed to a no-op: the G-wave boot tests exercise wiring, not seeding
// (the seed has dedicated tests in internal/bootstrapauth and
// auth_lifecycle_boot_test.go).
func swapPGSeams(t *testing.T, probe func(context.Context, *sql.DB, pgpools.Role, bool) (pgpools.Report, error)) {
	t.Helper()
	oldProbe, oldOpen := pgPoolsProbe, pgPoolsOpen
	oldSeed := authLifecycleSeed
	if probe != nil {
		pgPoolsProbe = probe
	}
	authLifecycleSeed = func(context.Context, db.ExecQueryer, func(string) string, *localtelemetry.Instruments, *slog.Logger, bootstrapauth.GovernanceAuditAppender) error {
		return nil
	}
	t.Cleanup(func() {
		pgPoolsProbe, pgPoolsOpen = oldProbe, oldOpen
		authLifecycleSeed = oldSeed
	})
}

func compatibleProbe(context.Context, *sql.DB, pgpools.Role, bool) (pgpools.Report, error) {
	return pgpools.Report{Verdict: pgpools.VerdictCompatible}, nil
}

// TestOpenPGPoolsZeroDSNOpensNothing pins the golden invariant:
// with no cohesive DSN set the boot opens zero pools and registers
// zero closers, so /metrics stays byte-identical.
func TestOpenPGPoolsZeroDSNOpensNothing(t *testing.T) {
	srv := api.NewServer("key")
	b := &boot{api: srv}
	pg, err := openPGPools(b, srv, pgEnv(nil), nil)
	if err != nil || pg != nil {
		t.Fatalf("openPGPools(zero DSN) = (%v, %v), want (nil, nil)", pg, err)
	}
	if len(b.pools) != 0 {
		t.Fatalf("closers = %d, want 0", len(b.pools))
	}
	// Only a MAX_CONNS stray still opens nothing (LoadConfig is
	// never reached without a DSN).
	pg, err = openPGPools(b, srv, pgEnv(map[string]string{pgpools.ReadMaxConnsEnv: "8"}), nil)
	if err != nil || pg != nil {
		t.Fatalf("openPGPools(max only) = (%v, %v), want (nil, nil)", pg, err)
	}
}

func TestOpenPGPoolsRefusals(t *testing.T) {
	srv := api.NewServer("key")
	for name, vars := range map[string]map[string]string{
		"ceiling below floor": {pgpools.ReadDSNEnv: pgReadDSN, pgpools.ReadMaxConnsEnv: "1"},
		"unparseable dsn":     {pgpools.ReadDSNEnv: "://nope"},
		"shared login":        {pgpools.ReadDSNEnv: pgReadDSN, pgpools.AuthWriteDSNEnv: pgReadDSN},
	} {
		b := &boot{api: srv}
		pg, err := openPGPools(b, srv, pgEnv(vars), nil)
		if err == nil || pg != nil {
			t.Fatalf("%s: openPGPools = (%v, %v), want a refusal", name, pg, err)
		}
		if strings.Contains(err.Error(), "pw@") {
			t.Fatalf("%s: error echoes DSN text: %v", name, err)
		}
	}
}

func TestOpenPGPoolsTelemetryAndOpenFailures(t *testing.T) {
	srv := api.NewServer("key")
	vars := map[string]string{pgpools.ReadDSNEnv: pgReadDSN}
	swapPGSeams(t, compatibleProbe)
	oldTel := telemetryBuilder
	telemetryBuilder = func(func(string) string, *slog.Logger) (*telemetry, error) {
		return nil, errors.New("tel boom")
	}
	t.Cleanup(func() { telemetryBuilder = oldTel })
	b := &boot{api: srv}
	if _, err := openPGPools(b, srv, pgEnv(vars), nil); err == nil {
		t.Fatal("telemetry failure = nil error, want a refusal")
	}
	telemetryBuilder = oldTel
	pgPoolsOpen = func(pgpools.Config, pgpools.OpenOptions) (*pgpools.Pools, error) {
		return nil, errors.New("open boom")
	}
	b = &boot{api: srv}
	if _, err := openPGPools(b, srv, pgEnv(vars), nil); err == nil {
		t.Fatal("open failure = nil error, want a refusal")
	}
}

func TestOpenPGPoolsProbesOncePerRole(t *testing.T) {
	srv := api.NewServer("key")
	probed := map[pgpools.Role]int{}
	swapPGSeams(t, func(_ context.Context, _ *sql.DB, role pgpools.Role, _ bool) (pgpools.Report, error) {
		probed[role]++
		return pgpools.Report{Verdict: pgpools.VerdictCompatible}, nil
	})
	log, buf := bootLog()
	b := &boot{api: srv}
	vars := map[string]string{
		pgpools.ReadDSNEnv: pgReadDSN, pgpools.AuthWriteDSNEnv: pgAuthDSN,
		pgpools.AdminWriteDSNEnv: pgAdminDSN, pgpools.AuditWriteDSNEnv: pgAuditDSN,
	}
	pg, err := openPGPools(b, srv, pgEnv(vars), log)
	if err != nil || pg == nil {
		t.Fatalf("openPGPools = (%v, %v)", pg, err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	for _, role := range pgpools.AllRoles() {
		if probed[role] != 1 {
			t.Fatalf("probes[%s] = %d, want exactly 1", role, probed[role])
		}
	}
	if pg.PerReplicaConns() != 24 {
		t.Fatalf("PerReplicaConns = %d, want 24", pg.PerReplicaConns())
	}
	if !pg.HasAudit() || pg.Telemetry() == nil {
		t.Fatal("audit/telemetry must be staged")
	}
	for name, get := range map[string]func() (*sql.DB, []string){
		"read": pg.Read, "auth": pg.AuthWrite, "admin": pg.AdminWrite,
		"auditOrAuth": pg.AuditOrAuthWrite, "auditOrAdmin": pg.AuditOrAdminWrite,
	} {
		db, miss := get()
		if db == nil || len(miss) != 0 {
			t.Fatalf("%s = (%v, %v), want a ready DB", name, db, miss)
		}
	}
	names := closerNames(b)
	if len(names) != 2 || names[0] != otelProvidersCloser || names[1] != pgPoolsCloser {
		t.Fatalf("closers = %v, want [otel_providers pg_pools]", names)
	}
	if !strings.Contains(buf.String(), `"msg":"pg pools configured"`) ||
		!strings.Contains(buf.String(), `"msg":"pg pool schema probe passed"`) {
		t.Fatalf("logs lack boot lines:\n%s", buf.String())
	}
}

func TestOpenPGPoolsProbeFailuresMarkUnready(t *testing.T) {
	srv := api.NewServer("key")
	swapPGSeams(t, func(_ context.Context, _ *sql.DB, role pgpools.Role, _ bool) (pgpools.Report, error) {
		switch role {
		case pgpools.Read:
			return pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"table widgets"}}, nil
		case pgpools.AuthWrite:
			return pgpools.Report{}, errors.New("dial boom")
		default:
			return pgpools.Report{Verdict: pgpools.VerdictCompatible}, nil
		}
	})
	log, buf := bootLog()
	b := &boot{api: srv}
	vars := map[string]string{
		pgpools.ReadDSNEnv: pgReadDSN, pgpools.AuthWriteDSNEnv: pgAuthDSN,
		pgpools.AdminWriteDSNEnv: pgAdminDSN,
	}
	pg, err := openPGPools(b, srv, pgEnv(vars), log)
	if err != nil || pg == nil {
		t.Fatalf("probe failures must not refuse boot: (%v, %v)", pg, err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	if db, miss := pg.Read(); db != nil || len(miss) != 1 || !strings.Contains(miss[0], "table widgets") {
		t.Fatalf("Read = (%v, %v), want the probe missing piece", db, miss)
	}
	if db, miss := pg.AuthWrite(); db != nil || len(miss) != 1 || !strings.Contains(miss[0], "failed (reason=") {
		t.Fatalf("AuthWrite = (%v, %v), want a failed-probe missing piece", db, miss)
	}
	if db, miss := pg.AdminWrite(); db == nil || len(miss) != 0 {
		t.Fatalf("AdminWrite = (%v, %v), want ready", db, miss)
	}
	// No audit pool: audit appends fall back per family.
	if db, miss := pg.AuditOrAdminWrite(); db == nil || len(miss) != 0 {
		t.Fatalf("AuditOrAdminWrite = (%v, %v), want the admin fallback", db, miss)
	}
	if db, _ := pg.AuditOrAuthWrite(); db != nil {
		t.Fatal("AuditOrAuthWrite must inherit the auth probe failure")
	}
	if pg.HasAudit() {
		t.Fatal("HasAudit = true without an audit DSN")
	}
	if !strings.Contains(buf.String(), `"msg":"pg pool schema probe did not pass`) ||
		!strings.Contains(buf.String(), `"msg":"pg pool schema probe failed"`) {
		t.Fatalf("logs lack probe failure lines:\n%s", buf.String())
	}
}

func TestPGPoolsAccessorsNilAndStaged(t *testing.T) {
	var nilPG *pgPoolsBoot
	for name, get := range map[string]func() (*sql.DB, []string){
		"read": nilPG.Read, "auth": nilPG.AuthWrite, "admin": nilPG.AdminWrite,
		"auditOrAuth": nilPG.AuditOrAuthWrite, "auditOrAdmin": nilPG.AuditOrAdminWrite,
	} {
		db, miss := get()
		if db != nil || len(miss) != 1 {
			t.Fatalf("nil %s = (%v, %v), want one missing piece", name, db, miss)
		}
	}
	if nilPG.HasAudit() || nilPG.Configured(pgpools.Read) || nilPG.PerReplicaConns() != 0 || nilPG.Telemetry() != nil {
		t.Fatal("nil boot accessors must report empty")
	}
	var nilBoot *boot
	if db, miss := nilBoot.pgRead(); db != nil || len(miss) != 1 {
		t.Fatalf("nil boot pgRead = (%v, %v)", db, miss)
	}
	if db, miss := nilBoot.pgAdminWrite(); db != nil || len(miss) != 1 {
		t.Fatalf("nil boot pgAdminWrite = (%v, %v)", db, miss)
	}
	// Staged but unprobed: configured, not ready.
	p := &pgPoolsBoot{readDB: stagedDB(t, 3)}
	if !p.Configured(pgpools.Read) || p.Configured(pgpools.AuthWrite) {
		t.Fatal("Configured mismatch on staged boot")
	}
	if db, miss := p.Read(); db != nil || len(miss) != 1 || !strings.Contains(miss[0], "not run") {
		t.Fatalf("unprobed Read = (%v, %v), want the not-run missing piece", db, miss)
	}
	if p.PerReplicaConns() != 3 {
		t.Fatalf("staged PerReplicaConns = %d, want 3", p.PerReplicaConns())
	}
	if db := p.dbFor(pgpools.Role("bogus")); db != nil {
		t.Fatal("dbFor(bogus) must be nil")
	}
}

func TestAuthPoolsAdapter(t *testing.T) {
	var nilPools *authPools
	if _, ok := nilPools.DB(); ok {
		t.Fatal("nil authPools.DB must be absent")
	}
	if _, ok := nilPools.AuditDB(); ok {
		t.Fatal("nil authPools.AuditDB must be absent")
	}
	if nilPools.PerReplicaConns() != 0 {
		t.Fatal("nil authPools demand must be 0")
	}
	auth := stagedDB(t, 6)
	audit := stagedDB(t, 2)
	pools := &authPools{pg: stagedPGFull(nil, auth, nil, audit)}
	if db, ok := pools.DB(); !ok || db != auth {
		t.Fatal("DB must be the auth writer pool")
	}
	if db, ok := pools.AuditDB(); !ok || db != audit {
		t.Fatal("AuditDB must prefer the dedicated audit pool")
	}
	if pools.PerReplicaConns() != 8 {
		t.Fatalf("PerReplicaConns = %d, want 8", pools.PerReplicaConns())
	}
	pools = &authPools{pg: stagedPGFull(nil, auth, nil, nil)}
	if db, ok := pools.AuditDB(); !ok || db != auth {
		t.Fatal("AuditDB must fall back to the auth writer pool")
	}
	if pools.PerReplicaConns() != 6 {
		t.Fatalf("PerReplicaConns = %d, want 6", pools.PerReplicaConns())
	}
	unready := &authPools{pg: &pgPoolsBoot{authDB: auth}}
	if _, ok := unready.DB(); ok {
		t.Fatal("unprobed auth pool must not serve")
	}
}

func TestPGPoolsBootCoverageEdges(t *testing.T) {
	// probeAll over a staged boot (no live pools) is a no-op.
	staged := stagedPGRead(stagedDB(t, 2))
	staged.probeAll(nil, false)

	// Writer-kind missing pieces on a boot with only read staged.
	if db, miss := staged.AdminWrite(); db != nil || len(miss) != 1 ||
		!strings.HasPrefix(miss[0], "writer pool (") {
		t.Fatalf("AdminWrite on read-only boot = (%v, %v)", db, miss)
	}
	if db, miss := staged.AuthWrite(); db != nil || len(miss) != 1 ||
		!strings.HasPrefix(miss[0], "writer pool (") {
		t.Fatalf("AuthWrite on read-only boot = (%v, %v)", db, miss)
	}

	// authPools demand over real cohesive pools (defaults 6+2).
	srv := api.NewServer("key")
	swapPGSeams(t, compatibleProbe)
	b := &boot{api: srv}
	pg, err := openPGPools(b, srv, pgEnv(map[string]string{
		pgpools.AuthWriteDSNEnv: pgAuthDSN, pgpools.AuditWriteDSNEnv: pgAuditDSN,
	}), nil)
	if err != nil || pg == nil {
		t.Fatalf("openPGPools = (%v, %v)", pg, err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	pools := &authPools{pg: pg}
	if got := pools.PerReplicaConns(); got != 8 {
		t.Fatalf("pools-backed PerReplicaConns = %d, want 8", got)
	}
	if got := pg.PerReplicaConns(); got != 8 {
		t.Fatalf("PerReplicaConns = %d, want 8", got)
	}
}
