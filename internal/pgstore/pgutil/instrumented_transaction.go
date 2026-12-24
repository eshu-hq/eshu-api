// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgutil

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/telemetry"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var (
	_ db.ExecQueryer                    = (*InstrumentedDB)(nil)
	_ db.Beginner                       = (*InstrumentedDB)(nil)
	_ db.ReadOnlyRepeatableReadBeginner = (*InstrumentedDB)(nil)
	_ db.Transaction                    = (*instrumentedTransaction)(nil)
)

// Begin proxies to the inner database if it implements db.Beginner, wrapping
// the returned transaction so its ExecContext/QueryContext calls still record
// eshu_dp_postgres_query_duration_seconds.
func (database *InstrumentedDB) Begin(ctx context.Context) (db.Transaction, error) {
	beginner, ok := database.Inner.(db.Beginner)
	if !ok {
		return nil, fmt.Errorf("inner database does not support transactions")
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return database.instrumentTransaction(tx), nil
}

// BeginReadOnlyRepeatableRead proxies the snapshot transaction capability and
// preserves query duration instrumentation inside the returned transaction.
func (database *InstrumentedDB) BeginReadOnlyRepeatableRead(ctx context.Context) (db.Transaction, error) {
	beginner, ok := database.Inner.(db.ReadOnlyRepeatableReadBeginner)
	if !ok {
		return nil, fmt.Errorf("inner database does not support read-only repeatable-read transactions")
	}
	tx, err := beginner.BeginReadOnlyRepeatableRead(ctx)
	if err != nil {
		return nil, err
	}
	return database.instrumentTransaction(tx), nil
}

// Conn forwards dedicated-connection acquisition to the inner database when
// supported, preserving session-scoped advisory lock ownership across
// InstrumentedDB wrappers.
func (database *InstrumentedDB) Conn(ctx context.Context) (*sql.Conn, error) {
	provider, ok := database.Inner.(interface {
		Conn(context.Context) (*sql.Conn, error)
	})
	if !ok {
		return nil, fmt.Errorf("inner database %T does not support dedicated connections", database.Inner)
	}
	return provider.Conn(ctx)
}

func (database *InstrumentedDB) instrumentTransaction(tx db.Transaction) db.Transaction {
	return &instrumentedTransaction{
		tx:          tx,
		instruments: database.Instruments,
		storeName:   database.StoreName,
	}
}

// instrumentedTransaction wraps a db.Transaction so its ExecContext and
// QueryContext calls record the same eshu_dp_postgres_query_duration_seconds
// histogram InstrumentedDB records for non-transactional calls without
// emitting per-statement spans.
type instrumentedTransaction struct {
	tx          db.Transaction
	instruments *telemetry.Instruments
	storeName   string
}

// ExecContext wraps the inner transaction's ExecContext with duration metrics.
func (t *instrumentedTransaction) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	start := time.Now()
	result, err := t.tx.ExecContext(ctx, query, args...)
	t.record(ctx, "write", start)
	return result, err
}

// QueryContext wraps the inner transaction's QueryContext with duration metrics.
func (t *instrumentedTransaction) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	start := time.Now()
	rows, err := t.tx.QueryContext(ctx, query, args...)
	t.record(ctx, "read", start)
	return rows, err
}

func (t *instrumentedTransaction) record(ctx context.Context, operation string, start time.Time) {
	if t.instruments == nil {
		return
	}
	t.instruments.PostgresQueryDuration.Record(
		ctx, time.Since(start).Seconds(),
		metric.WithAttributes(
			attribute.String("operation", operation),
			attribute.String("store", t.storeName),
		),
	)
}

// Commit commits the wrapped transaction.
func (t *instrumentedTransaction) Commit() error { return t.tx.Commit() }

// Rollback rolls back the wrapped transaction.
func (t *instrumentedTransaction) Rollback() error { return t.tx.Rollback() }
