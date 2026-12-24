// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/eshu-hq/eshu-api/internal/adminmut/reindexreq"
	adminmutstore "github.com/eshu-hq/eshu-api/internal/pgstore/adminmut"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/gofence"
	maintenancestore "github.com/eshu-hq/eshu-api/internal/pgstore/maintenance"
	"github.com/eshu-hq/eshu-api/internal/query/admin"
	"github.com/eshu-hq/eshu-api/internal/query/admin/audit"
	"github.com/eshu-hq/eshu-api/internal/query/admin/retirement"
	"github.com/eshu-hq/eshu-api/internal/query/admin/scoperetirement"
	"github.com/eshu-hq/eshu-api/internal/query/admin/store"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/recovery"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

func newPostgresAdminStore(database *sql.DB, instruments *telemetry.Instruments) admin.Store {
	return store.NewStoreWithInstruments(database, instruments)
}

func newCoreAdminRecovery(database *sql.DB, instruments *telemetry.Instruments) (admin.RecoveryService, error) {
	if database == nil {
		return nil, nil
	}
	handler, err := recovery.NewHandler(
		adminmutstore.NewRecoveryStore(adminmutstore.SQLDB{DB: database}, adminmutstore.WithRecoveryInstruments(instruments)),
	)
	if err != nil {
		return nil, fmt.Errorf("new recovery handler: %w", err)
	}
	return handler, nil
}

func newCoreAdminReindexer(database *sql.DB) (admin.ReindexRequester, error) {
	if database == nil {
		return nil, nil
	}
	reindexer, err := reindexreq.NewStatusRequestHandler(
		maintenancestore.NewStatusRequestStore(adminmutstore.SQLDB{DB: database}),
	)
	if err != nil {
		return nil, fmt.Errorf("new status request handler: %w", err)
	}
	return reindexer, nil
}

func newCoreAdminRepositoryReindexer(database *sql.DB) admin.RepositoryReindexRequester {
	if database == nil {
		return nil
	}
	return maintenancestore.NewRepositoryReindexStore(adminmutstore.SQLDB{DB: database})
}

func newGoEvidenceFencer(database db.ExecQueryer, instruments *telemetry.Instruments) gofence.Store {
	return gofence.NewStore(database).
		WithHolderReopener(adminmutstore.ReopenSupplyChainImpactHolderInTransaction).
		WithGoEvidenceLockObserver(func(ctx context.Context, wait time.Duration, timedOut bool) {
			instruments.RecordGoFenceAdvisoryLockWait(ctx, wait, timedOut)
		})
}

func newCoreAdminRetirementHandler(
	database *sql.DB,
	catalog retirement.Catalog,
	auditAppender audit.Appender,
	instruments *telemetry.Instruments,
) *retirement.Handler {
	if database == nil {
		return &retirement.Handler{}
	}
	writerHandle := adminmutstore.SQLDB{DB: database}
	return &retirement.Handler{
		Catalog: catalog,
		Triggerer: &retirement.Trigger{
			Marker:      adminmutstore.NewRetirementStore(writerHandle),
			Fencer:      adminmutstore.NewRetirementFencer(writerHandle, writerHandle).WithGoEvidenceFencer(newGoEvidenceFencer(writerHandle, instruments)),
			Instruments: instruments,
			Audit:       auditAppender,
		},
		Audit: auditAppender,
	}
}

func newCoreAdminScopeRetirementHandler(
	database *sql.DB,
	graph querycontract.GraphQuery,
	auditAppender audit.Appender,
) *scoperetirement.Handler {
	if database == nil {
		return &scoperetirement.Handler{}
	}
	h := adminmutstore.SQLDB{DB: database}
	return &scoperetirement.Handler{
		Store: adminmutstore.NewScopeRetirementStore(h, h),
		Graph: graph,
		Audit: auditAppender,
	}
}
