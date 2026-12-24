// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// adminMutationRuntime is the shared state of the admin mutation lanes for
// one boot: the cohesive admin writer pool (b.pgPools, #889), the
// telemetry the lanes emit on, and the memoized audit appender.
//
// The function fields are the production seams; tests replace them on
// their own runtime, so no package state changes.
type adminMutationRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry   func(func(string) string, *slog.Logger) (*telemetry, error)
	newAuditStore    func(*sql.DB, *coreserve.Instruments, *slog.Logger) coreserve.GovernanceAuditSummaryReader
	newAuditAppender func(coreserve.GovernanceAuditSummaryReader) coreserve.GovernanceAuditAppender

	// perReplicaConns is the admin writer (plus optional audit) pool
	// demand, set by prepare from the cohesive pool ceilings.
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

// adminMutationLongWriteConfigured reports whether the cohesive
// admin writer DSN is set: every admin mutation lane (including the
// long-running #327 recover-generations, #328 refinalize, and #333
// repository-retirements) rides the one AdminWrite pool (#889), so
// its presence keys the long-write drain floor.
func adminMutationLongWriteConfigured(getenv func(string) string) bool {
	return envPresent(getenv, pgpools.AdminWriteDSNEnv)
}

// prepare validates the lane operations against core's registry and
// wires the lane telemetry. The writer and audit pools themselves
// were opened and probed once by openPGPools (#889); prepare only
// records this runtime on the boot and acquires telemetry. A
// missing AdminWrite DSN does not refuse the boot (the wirer
// reports it as the lane's missing piece).
func (rt *adminMutationRuntime) prepare(ops []api.AdminMutationOp) error {
	for _, op := range ops {
		if _, ok := adminMutationManifest(coreserve.AdminMutationOperationID(op)); !ok {
			return fmt.Errorf("no writer pool family for operation %s", op)
		}
	}
	configured := rt.b.pgPools.Configured(pgpools.AdminWrite)
	rt.log.Info("admin mutation pools configured",
		"configured", configured,
		"audit", rt.b.pgPools.HasAudit(),
		"per_replica_conns", rt.b.pgPools.PerReplicaConns(),
		"primary_line_total", poolbudget.PrimaryLine(rt.b.pgPools.PerReplicaConns()).Total(),
	)
	if !configured {
		return nil
	}
	if rt.b.pgPools.pools != nil {
		rt.perReplicaConns = rt.b.pgPools.pools.MaxConns(pgpools.AdminWrite)
		if rt.b.pgPools.HasAudit() {
			rt.perReplicaConns += rt.b.pgPools.pools.MaxConns(pgpools.AuditWrite)
		}
	}
	rt.b.adminMutation = rt
	tel, _, err := rt.laneTelemetry()
	if err != nil {
		return err
	}
	rt.tel = tel
	return nil
}

// laneTelemetry reuses the auth library's providers when the auth compute
// boot built them, and otherwise builds lane-owned providers whose closer
// it records. owned reports the second case.
func (rt *adminMutationRuntime) laneTelemetry() (*telemetry, bool, error) {
	if rt.b != nil && rt.b.pgPools != nil && rt.b.pgPools.tel != nil {
		return rt.b.pgPools.tel, false, nil
	}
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

// writer returns the cohesive admin writer pool for op, or the
// missing pieces naming its DSN variable.
func (rt *adminMutationRuntime) writer(op api.AdminMutationOp) (*sql.DB, []string) {
	if _, ok := adminMutationManifest(coreserve.AdminMutationOperationID(op)); !ok {
		return nil, []string{"writer pool (" + pgpools.AdminWriteDSNEnv + ")"}
	}
	return rt.b.pgAdminWrite()
}

// instruments returns core's instruments on the lane telemetry, or nil
// (emission off) when no pool opened.
func (rt *adminMutationRuntime) instruments() *coreserve.Instruments {
	if rt.tel == nil {
		return nil
	}
	return rt.tel.instruments
}

// probeRole reports the one cohesive AdminWrite boot probe verdict
// (#889): the role was already probed once by openPGPools against
// the union census, so a ready pool passes and an unready pool
// returns its recorded missing pieces. No second probe runs.
func (rt *adminMutationRuntime) probeRole(_ context.Context, _ string, _ *sql.DB, _ []coreserve.AdminMutationGrant) []string {
	_, missing := rt.b.pgAdminWrite()
	return missing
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
	db, missing := rt.b.pgPools.AuditOrAdminWrite()
	if len(missing) > 0 || db == nil {
		if len(missing) == 0 {
			missing = []string{"audit pool (" + pgpools.AuditWriteDSNEnv + ")"}
		}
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

// authPerReplicaConns is the per-replica demand of the auth-side
// cohesive pools (auth writer plus optional audit).
func authPerReplicaConns(p *authPools) int {
	return p.PerReplicaConns()
}
