// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// pgPoolsCloser is the drain closer name of the cohesive pools.
const pgPoolsCloser = "pg_pools"

// pgProbeTimeout bounds one cohesive boot probe.
const pgProbeTimeout = 5 * time.Second

// Boot seams, swapped by unit tests (the telemetryBuilder pattern).
var (
	pgPoolsProbe = pgpools.ProbeRole
	pgPoolsOpen  = pgpools.Open
)

// pgPoolsBoot is the single reviewed home for the cohesive Postgres
// pools (#889): the open *pgpools.Pools, the one boot probe verdict
// per configured role, and the shared telemetry the pool gauges
// register on. Every lane reads its DB through the accessors here;
// no other production file in cmd/eshu-api opens a Postgres pool.
//
// A nil *pgPoolsBoot is the zero-DSN boot: every accessor reports
// its role's DSN variable as the missing piece, so lanes answer the
// local 503 and /metrics stays byte-identical to the flag-off
// golden (zero pools, zero OTEL DB stats).
type pgPoolsBoot struct {
	pools *pgpools.Pools
	tel   *telemetry

	// Plain per-role DB handles copied from pools at open. The
	// accessors read these (not pools) so unit tests can stage a
	// boot over scripted *sql.DB handles without a live DSN.
	readDB  *sql.DB
	authDB  *sql.DB
	adminDB *sql.DB
	auditDB *sql.DB

	readReady  bool
	readMiss   []string
	authReady  bool
	authMiss   []string
	adminReady bool
	adminMiss  []string
	auditReady bool
	auditMiss  []string

	// probeRole is the probe seam (pgpools.ProbeRole in production);
	// unit and live tests replace it per boot.
	probeRole func(context.Context, *sql.DB, pgpools.Role, bool) (pgpools.Report, error)
	// openPools is the open seam (pgpools.Open in production).
	openPools func(pgpools.Config, pgpools.OpenOptions) (*pgpools.Pools, error)
	// buildTel is the telemetry seam (telemetryBuilder in production).
	buildTel func(func(string) string, *slog.Logger) (*telemetry, error)
}

// openPGPools opens the cohesive pools once per boot. When none of
// the four DSNs is present it returns nil, nil immediately: zero
// pools, zero telemetry, zero OTEL DB stats. Otherwise it loads and
// validates the config, builds the shared telemetry, registers the
// pg_* gauges and connect-failure counters, opens the pools lazily
// through core's bounded connector, records the pg_pools closer,
// and runs at most one boot probe per configured role. A probe
// failure never refuses the boot: it marks the role unready with
// its missing pieces so its lanes answer the local 503.
func openPGPools(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) (*pgPoolsBoot, error) {
	if !envPresent(getenv, pgpools.ReadDSNEnv, pgpools.AuthWriteDSNEnv, pgpools.AdminWriteDSNEnv, pgpools.AuditWriteDSNEnv) {
		return nil, nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	p := &pgPoolsBoot{probeRole: pgPoolsProbe, openPools: pgPoolsOpen, buildTel: telemetryBuilder}
	if err := p.open(b, srv, getenv, log); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *pgPoolsBoot) open(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) error {
	cfg, err := pgpools.LoadConfig(getenv)
	if err != nil {
		return fmt.Errorf("eshu-api: pg pools: %w", err)
	}
	tel, err := p.buildTel(getenv, log)
	if err != nil {
		return fmt.Errorf("eshu-api: pg pools: otel providers: %w", err)
	}
	p.tel = tel
	counters := make(map[pgpools.Role]func(string), len(cfg.Configured()))
	for _, role := range cfg.Configured() {
		fn, err := tel.providers.RegisterConnectFailures(role.PoolLabel(), pgpools.ConnectReasons())
		if err != nil {
			tel.shutdown(context.Background())
			return fmt.Errorf("eshu-api: pg pools: %w", err)
		}
		counters[role] = fn
	}
	pools, err := p.openPools(cfg, pgpools.OpenOptions{
		Connector: func(inner driver.Connector) driver.Connector {
			return coreserve.NewBoundedConnector(inner, log)
		},
		OnConnectFailure: func(role pgpools.Role, reason string) {
			if fn, ok := counters[role]; ok {
				fn(reason)
			}
		},
	})
	if err != nil {
		tel.shutdown(context.Background())
		return fmt.Errorf("eshu-api: pg pools: %w", err)
	}
	p.pools = pools
	p.readDB, _ = pools.DB(pgpools.Read)
	p.authDB, _ = pools.DB(pgpools.AuthWrite)
	p.adminDB, _ = pools.DB(pgpools.AdminWrite)
	p.auditDB, _ = pools.DB(pgpools.AuditWrite)
	b.opened(pgPoolsCloser, func(context.Context) { _ = pools.Close() })
	b.opened(otelProvidersCloser, tel.shutdown)
	for _, role := range pools.Configured() {
		db, _ := pools.DB(role)
		if err := tel.providers.RegisterDBStats(role.PoolLabel(), db); err != nil {
			return fmt.Errorf("eshu-api: pg pools: %w", err)
		}
	}
	srv.WithMetricsAppender(tel.writeMetrics)
	tel.installGlobals()
	log.Info("pg pools configured",
		"configured", roleNamesOf(cfg.Configured()),
		"per_replica_conns", pools.PerReplicaConns())
	p.probeAll(log, cfg.Has(pgpools.AuditWrite))
	return nil
}

func roleNamesOf(roles []pgpools.Role) []string {
	out := make([]string, 0, len(roles))
	for _, r := range roles {
		out = append(out, string(r))
	}
	return out
}

// probeAll runs the one boot probe per configured role and records
// the verdicts. includeAudit folds the audit-append grants into the
// auth/admin censuses when no dedicated audit pool is configured.
func (p *pgPoolsBoot) probeAll(log *slog.Logger, hasAudit bool) {
	if p.pools == nil {
		return
	}
	for _, role := range p.pools.Configured() {
		db, _ := p.pools.DB(role)
		ready, missing := p.probeOne(log, role, db, !hasAudit)
		switch role {
		case pgpools.Read:
			p.readReady, p.readMiss = ready, missing
		case pgpools.AuthWrite:
			p.authReady, p.authMiss = ready, missing
		case pgpools.AdminWrite:
			p.adminReady, p.adminMiss = ready, missing
		case pgpools.AuditWrite:
			p.auditReady, p.auditMiss = ready, missing
		}
	}
}

func (p *pgPoolsBoot) probeOne(log *slog.Logger, role pgpools.Role, db *sql.DB, includeAudit bool) (bool, []string) {
	ctx, cancel := context.WithTimeout(context.Background(), pgProbeTimeout)
	defer cancel()
	start := time.Now()
	report, err := p.probeRole(ctx, db, role, includeAudit)
	elapsed := time.Since(start)
	roleName := string(role) + " role"
	if err != nil {
		reason := pgProbeReason(err)
		log.Warn("pg pool schema probe failed",
			"role", roleName, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return false, []string{fmt.Sprintf("schema probe for the %s: failed (reason=%s)", roleName, reason)}
	}
	attrs := []any{"role", roleName, "verdict", string(report.Verdict),
		"missing", len(report.Missing), "duration_ms", elapsed.Milliseconds()}
	if report.Compatible() {
		log.Info("pg pool schema probe passed", attrs...)
		return true, nil
	}
	log.Warn("pg pool schema probe did not pass; role lanes left unconfigured", attrs...)
	return false, []string{fmt.Sprintf("schema probe for the %s: %s (missing: %s)",
		roleName, report.Verdict, strings.Join(report.Missing, ", "))}
}

// pgProbeReason classifies a probe error into a closed label.
func pgProbeReason(err error) string { return adminMutationProbeReason(err) }

func errors_AsConnect(err error, target *interface{ Reason() string }) bool {
	for e := err; e != nil; {
		if c, ok := e.(interface{ Reason() string }); ok {
			*target = c
			return true
		}
		u, ok := e.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		e = u.Unwrap()
	}
	return false
}

// roleDB is the shared accessor core: configured-and-probed-ready
// serves the DB; anything else is the missing pieces.
func (p *pgPoolsBoot) roleDB(role pgpools.Role, ready bool, miss []string) (*sql.DB, []string) {
	kind := "writer"
	if role == pgpools.Read {
		kind = "reader"
	}
	if p == nil {
		return nil, []string{kind + " pool (" + role.DSNEnv() + ")"}
	}
	db := p.dbFor(role)
	if db == nil {
		return nil, []string{kind + " pool (" + role.DSNEnv() + ")"}
	}
	if !ready {
		if len(miss) > 0 {
			return nil, miss
		}
		return nil, []string{"schema probe for the " + string(role) + " role: not run"}
	}
	return db, nil
}

// dbFor returns the staged DB handle for role, or nil.
func (p *pgPoolsBoot) dbFor(role pgpools.Role) *sql.DB {
	if p == nil {
		return nil
	}
	switch role {
	case pgpools.Read:
		return p.readDB
	case pgpools.AuthWrite:
		return p.authDB
	case pgpools.AdminWrite:
		return p.adminDB
	case pgpools.AuditWrite:
		return p.auditDB
	default:
		return nil
	}
}

// Read returns the shared read pool when it is configured and its
// boot probe passed.
func (p *pgPoolsBoot) Read() (*sql.DB, []string) {
	if p == nil {
		return nil, []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	return p.roleDB(pgpools.Read, p.readReady, p.readMiss)
}

// AuthWrite returns the auth writer pool when ready.
func (p *pgPoolsBoot) AuthWrite() (*sql.DB, []string) {
	if p == nil {
		return nil, []string{"writer pool (" + pgpools.AuthWriteDSNEnv + ")"}
	}
	return p.roleDB(pgpools.AuthWrite, p.authReady, p.authMiss)
}

// AdminWrite returns the admin writer pool when ready.
func (p *pgPoolsBoot) AdminWrite() (*sql.DB, []string) {
	if p == nil {
		return nil, []string{"writer pool (" + pgpools.AdminWriteDSNEnv + ")"}
	}
	return p.roleDB(pgpools.AdminWrite, p.adminReady, p.adminMiss)
}

// AuditOrAuthWrite returns the dedicated audit pool when configured
// and ready, else the auth writer pool.
func (p *pgPoolsBoot) AuditOrAuthWrite() (*sql.DB, []string) {
	if p.HasAudit() {
		return p.roleDB(pgpools.AuditWrite, p.auditReady, p.auditMiss)
	}
	return p.AuthWrite()
}

// AuditOrAdminWrite returns the dedicated audit pool when
// configured and ready, else the admin writer pool.
func (p *pgPoolsBoot) AuditOrAdminWrite() (*sql.DB, []string) {
	if p.HasAudit() {
		return p.roleDB(pgpools.AuditWrite, p.auditReady, p.auditMiss)
	}
	return p.AdminWrite()
}

// HasAudit reports whether the optional audit pool is configured.
func (p *pgPoolsBoot) HasAudit() bool {
	return p != nil && p.auditDB != nil
}

// Configured reports whether role's pool was opened (ready or not).
func (p *pgPoolsBoot) Configured(role pgpools.Role) bool {
	return p.dbFor(role) != nil
}

// PerReplicaConns is the summed pool demand, 0 on a nil boot.
func (p *pgPoolsBoot) PerReplicaConns() int {
	if p == nil {
		return 0
	}
	if p.pools != nil {
		return p.pools.PerReplicaConns()
	}
	total := 0
	for _, db := range []*sql.DB{p.readDB, p.authDB, p.adminDB, p.auditDB} {
		if db != nil {
			total += db.Stats().MaxOpenConnections
		}
	}
	return total
}

// Telemetry is the shared telemetry the pool gauges registered on,
// or nil on the zero-DSN boot.
func (p *pgPoolsBoot) Telemetry() *telemetry {
	if p == nil {
		return nil
	}
	return p.tel
}

// authPools adapts the cohesive pools to the auth library wiring:
// every legacy auth library pool maps to the auth writer pool, and
// the audit appends map to AuditOrAuthWrite.
type authPools struct{ pg *pgPoolsBoot }

// DB returns the auth writer pool when it is ready.
func (p *authPools) DB() (*sql.DB, bool) {
	if p == nil {
		return nil, false
	}
	db, miss := p.pg.AuthWrite()
	return db, len(miss) == 0 && db != nil
}

// AuditDB returns the audit-append pool when it is ready.
func (p *authPools) AuditDB() (*sql.DB, bool) {
	if p == nil {
		return nil, false
	}
	db, miss := p.pg.AuditOrAuthWrite()
	return db, len(miss) == 0 && db != nil
}

// PerReplicaConns is the auth-side pool demand (auth writer plus
// the optional audit pool when configured).
func (p *authPools) PerReplicaConns() int {
	if p == nil || p.pg == nil {
		return 0
	}
	if p.pg.pools != nil {
		n := p.pg.pools.MaxConns(pgpools.AuthWrite)
		if p.pg.HasAudit() {
			n += p.pg.pools.MaxConns(pgpools.AuditWrite)
		}
		return n
	}
	n := 0
	if p.pg.authDB != nil {
		n += p.pg.authDB.Stats().MaxOpenConnections
	}
	if p.pg.auditDB != nil {
		n += p.pg.auditDB.Stats().MaxOpenConnections
	}
	return n
}

// unifiedAuthPools adapts the cohesive pools for unified_auth_boot's
// session/audit pair.
func unifiedSessionDB(p *pgPoolsBoot) (*sql.DB, bool) {
	db, miss := p.AuthWrite()
	return db, len(miss) == 0 && db != nil
}

// pgRead is the nil-safe read accessor lanes call on their boot.
func (b *boot) pgRead() (*sql.DB, []string) {
	if b == nil {
		var p *pgPoolsBoot
		return p.Read()
	}
	return b.pgPools.Read()
}

// pgAdminWrite is the nil-safe admin writer accessor.
func (b *boot) pgAdminWrite() (*sql.DB, []string) {
	if b == nil {
		var p *pgPoolsBoot
		return p.AdminWrite()
	}
	return b.pgPools.AdminWrite()
}
