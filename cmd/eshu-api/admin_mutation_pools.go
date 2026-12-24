// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// Closed names of the admin mutation lane resources (eshu-hq/eshu-api#336):
// the drain closer of the writer and audit pools, and the pool labels of
// the eshu_api_db_pool_* gauges (admin_mutation_<op> per writer pool).
const (
	adminMutationPoolsCloser     = "admin_mutation_pools"
	adminMutationPoolLabelPrefix = "admin_mutation_"
	adminMutationAuditPoolLabel  = "admin_mutation_audit"
)

// adminMutationRuntime is the shared state of the admin mutation lanes for
// one boot: the writer and audit pools, the telemetry the lanes emit on,
// and the memoized audit appender. This file is the only production
// importer of internal/adminwrite (guarded in internal/adminwrite).
//
// The function fields are the production seams; tests replace them on
// their own runtime, so no package state changes.
type adminMutationRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	probe            adminMutationProbeFunc
	openPools        func(adminwrite.Config, ...adminwrite.OpenOption) (*adminwrite.Pools, error)
	buildTelemetry   func(func(string) string, *slog.Logger) (*telemetry, error)
	newAuditStore    func(*sql.DB, *coreserve.Instruments, *slog.Logger) coreserve.GovernanceAuditSummaryReader
	newAuditAppender func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender

	pools *adminwrite.Pools
	// perReplicaConns is the configured writer and audit pool demand on the
	// primary line, set when the pools open; the collector-failure reader
	// boot sums it with its own pool.
	perReplicaConns int
	tel             *telemetry
	audit           *adminMutationAudit
}

// adminMutationAudit is the memoized outcome of building the audit
// appender: a working appender, or the missing pieces.
type adminMutationAudit struct {
	appender coreserve.GovernanceAuditAppender
	missing  []string
}

// newAdminMutationRuntime returns a runtime over the production seams.
func newAdminMutationRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *adminMutationRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &adminMutationRuntime{
		b: b, srv: srv, getenv: getenv, log: log,
		probe:            coreserve.ProbeAdminMutationSchema,
		openPools:        adminwrite.Open,
		buildTelemetry:   telemetryBuilder,
		newAuditStore:    coreserve.NewGovernanceAuditStore,
		newAuditAppender: coreserve.NewGovernanceAuditAppender,
	}
}

// adminMutationDeps returns the lane boot deps for this boot. The shared
// auth context is core's own constructor: the host runs it only after
// RequireAuth accepted the shared key, so the audit actor matches today's
// forwarded calls (Mode shared, SubjectClass shared_token, AllScopes).
func (b *boot) adminMutationDeps(srv *api.Server, getenv func(string) string, log *slog.Logger) adminMutationBootDeps {
	return newAdminMutationRuntime(b, srv, getenv, log).deps()
}

// deps exposes the runtime as lane boot deps.
func (rt *adminMutationRuntime) deps() adminMutationBootDeps {
	return adminMutationBootDeps{
		Getenv:      rt.getenv,
		Log:         rt.log,
		UnifiedAuth: rt.b.unifiedAuthBoot(),
		AuthContext: coreserve.ContextWithSharedAuthContext,
		Prepare:     rt.prepare,
		Writer:      rt.writer,
		Audit:       rt.auditAppender,
		Probe:       rt.probeRole,
		Instruments: rt.instruments,
	}
}

// adminMutationLongWriteConfigured reports whether any of the three
// long-running admin mutation lanes (#327 recover-generations, #328
// refinalize, #333 repository-retirements) has its writer DSN set in
// getenv. Lives here because this file is the sole production importer
// of internal/adminwrite.
func adminMutationLongWriteConfigured(getenv func(string) string) bool {
	return envPresent(getenv, adminwrite.RecoverGenerations.DSNEnv()) ||
		envPresent(getenv, adminwrite.Refinalize.DSNEnv()) ||
		envPresent(getenv, adminwrite.RepositoryRetirements.DSNEnv())
}

// prepare loads, budget-checks, and opens the writer pools of ops whose
// writer DSN is present plus the audit pool, then wires their telemetry.
// Invalid configuration refuses the boot; a missing DSN does not (the
// wirer reports it, and stray MAX_CONNS without any writer DSN does not
// refuse boot). The pools never dial here. Closers are recorded before
// any later step can fail, so the boot unwind closes them; lane-owned
// telemetry closes before the pools.
func (rt *adminMutationRuntime) prepare(ops []api.AdminMutationOp) error {
	enabled := make([]adminwrite.Operation, 0, len(ops))
	var absent []adminwrite.Operation
	for _, op := range ops {
		w := adminwrite.Operation(op)
		if !w.Valid() {
			return fmt.Errorf("no writer pool family for operation %s", op)
		}
		if envPresent(rt.getenv, w.DSNEnv()) {
			enabled = append(enabled, w)
		} else {
			absent = append(absent, w)
		}
	}
	if len(enabled) == 0 {
		rt.log.Info("admin mutation pools configured",
			"configured", []string{},
			"missing", adminwriteNames(absent),
			"audit", envPresent(rt.getenv, adminwrite.AuditDSNEnv),
			"opens_pools", false,
			"per_replica_conns", 0,
			"primary_line_total", poolbudget.PrimaryLine(authPerReplicaConns(rt.b.authPools)).Total(),
		)
		return nil
	}
	cfg, err := adminwrite.LoadConfig(rt.getenv, enabled, adminwrite.WithAuditPool())
	if err != nil {
		return err
	}
	authDemand := authPerReplicaConns(rt.b.authPools)
	if err := validatePrimaryLine(authDemand, cfg.PerReplicaConns()); err != nil {
		return err
	}
	rt.log.Info("admin mutation pools configured",
		"configured", adminwriteNames(cfg.Configured()),
		"missing", adminwriteNames(cfg.Missing()),
		"audit", cfg.AuditConfigured(),
		"opens_pools", len(cfg.Configured()) > 0,
		"per_replica_conns", cfg.PerReplicaConns(),
		"primary_line_total", poolbudget.PrimaryLine(poolbudget.SaturatingAdd(authDemand, cfg.PerReplicaConns())).Total(),
	)
	// No writer, no lane: the wirer answers the local 503 whatever the audit
	// DSN says, so opening the audit pool or its telemetry here would hold
	// resources for a lane that cannot serve. The log line above already
	// names the missing writers and whether the audit DSN is set.
	if len(cfg.Configured()) == 0 {
		return nil
	}
	log := rt.log
	pools, err := rt.openPools(cfg, adminwrite.WithConnector(func(inner driver.Connector) driver.Connector {
		return coreserve.NewBoundedConnector(inner, log)
	}))
	if err != nil {
		return err
	}
	rt.pools, rt.perReplicaConns = pools, cfg.PerReplicaConns()
	rt.b.adminMutation = rt
	rt.b.opened(adminMutationPoolsCloser, func(context.Context) { _ = pools.Close() })
	tel, owned, err := rt.laneTelemetry()
	if err != nil {
		return err
	}
	rt.tel = tel
	for _, op := range cfg.Configured() {
		db, _ := pools.DB(op)
		if err := tel.providers.RegisterDBStats(adminMutationPoolLabelPrefix+string(op), db); err != nil {
			return err
		}
	}
	if db, ok := pools.AuditDB(); ok {
		if err := tel.providers.RegisterDBStats(adminMutationAuditPoolLabel, db); err != nil {
			return err
		}
	}
	if owned {
		// Auth compute off: the lane's own registry follows the
		// hand-rolled series on GET /metrics, and the otel global tracer
		// points at its provider for core's store spans.
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return nil
}

// laneTelemetry reuses the auth library's providers when the auth compute
// boot built them, and otherwise builds lane-owned providers whose closer
// it records. owned reports the second case.
func (rt *adminMutationRuntime) laneTelemetry() (*telemetry, bool, error) {
	if lib := rt.b.libraryAuth; lib != nil && lib.telemetry != nil {
		return lib.telemetry, false, nil
	}
	tel, err := rt.buildTelemetry(rt.getenv, rt.log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	rt.b.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

// writer returns op's writer pool, or the missing piece naming its DSN
// variable.
func (rt *adminMutationRuntime) writer(op api.AdminMutationOp) (*sql.DB, []string) {
	w := adminwrite.Operation(op)
	if rt.pools != nil {
		if db, ok := rt.pools.DB(w); ok {
			return db, nil
		}
	}
	return nil, []string{"writer pool (" + w.DSNEnv() + ")"}
}

// instruments returns core's instruments on the lane telemetry, or nil
// (emission off) when no pool opened.
func (rt *adminMutationRuntime) instruments() *coreserve.Instruments {
	if rt.tel == nil {
		return nil
	}
	return rt.tel.instruments
}

// probeRole runs the boot schema probe policy over db.
func (rt *adminMutationRuntime) probeRole(ctx context.Context, role string, db *sql.DB, grants []coreserve.AdminMutationGrant) []string {
	return probeAdminMutationRole(ctx, rt.probe, adminMutationProbeTimeout, rt.log, role, db, grants)
}

// auditAppender returns the governance audit appender over the probed
// audit pool, built once per boot, or the missing pieces. It never
// returns a typed-nil appender: a store without an append surface is a
// missing piece.
func (rt *adminMutationRuntime) auditAppender() (coreserve.GovernanceAuditAppender, []string) {
	if rt.audit == nil {
		rt.audit = rt.buildAudit()
	}
	return rt.audit.appender, rt.audit.missing
}

func (rt *adminMutationRuntime) buildAudit() *adminMutationAudit {
	var db *sql.DB
	ok := false
	if rt.pools != nil {
		db, ok = rt.pools.AuditDB()
	}
	if !ok {
		return &adminMutationAudit{missing: []string{"audit pool (" + adminwrite.AuditDSNEnv + ")"}}
	}
	if missing := rt.probeRole(context.Background(), "audit", db, coreserve.GovernanceAuditAppendGrants()); len(missing) > 0 {
		return &adminMutationAudit{missing: missing}
	}
	var appender coreserve.GovernanceAuditAppender
	if store := rt.newAuditStore(db, rt.instruments(), rt.log); store != nil {
		appender = rt.newAuditAppender(store)
	}
	if appender == nil {
		return &adminMutationAudit{missing: []string{"governance audit appender (the audit store has no append surface)"}}
	}
	return &adminMutationAudit{appender: appender}
}

// adminMutationManifest returns core's registry row for id.
func adminMutationManifest(id coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
	for _, op := range coreserve.AdminMutationOperations() {
		if op.ID == id {
			return op, true
		}
	}
	return coreserve.AdminMutationOperation{}, false
}

// authPerReplicaConns is the per-replica demand of the auth library pools
// the boot opened, the other primary-line family the writer pools sum with.
func authPerReplicaConns(p *authwrite.Pools) int {
	if p == nil {
		return 0
	}
	total := 0
	for _, pool := range p.Configured() {
		total = poolbudget.SaturatingAdd(total, p.MaxConns(pool))
	}
	return total
}

// adminwriteNames renders operations for a log line.
func adminwriteNames(ops []adminwrite.Operation) []string {
	out := make([]string, len(ops))
	for i, op := range ops {
		out[i] = string(op)
	}
	return out
}
