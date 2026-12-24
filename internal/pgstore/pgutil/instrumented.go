// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgutil

import (
	"context"
	"database/sql"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/telemetry"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// InstrumentedDB wraps a db.ExecQueryer with OTEL tracing and duration metrics.
type InstrumentedDB struct {
	Inner       db.ExecQueryer
	Tracer      trace.Tracer
	Instruments *telemetry.Instruments
	StoreName   string
}

// ExecContext wraps the inner ExecContext with tracing and metrics.
func (database *InstrumentedDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	start := time.Now()

	if database.Tracer != nil {
		var span trace.Span
		ctx, span = database.Tracer.Start(
			ctx, "postgres.exec",
			trace.WithAttributes(
				attribute.String("db.system", "postgresql"),
				attribute.String("db.operation", "exec"),
				attribute.String("eshu.store", database.StoreName),
			),
		)
		defer span.End()

		result, err := database.Inner.ExecContext(ctx, query, args...)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		if database.Instruments != nil {
			database.Instruments.PostgresQueryDuration.Record(
				ctx, time.Since(start).Seconds(),
				metric.WithAttributes(
					attribute.String("operation", "write"),
					attribute.String("store", database.StoreName),
				),
			)
		}
		return result, err
	}

	result, err := database.Inner.ExecContext(ctx, query, args...)
	if database.Instruments != nil {
		database.Instruments.PostgresQueryDuration.Record(
			ctx, time.Since(start).Seconds(),
			metric.WithAttributes(
				attribute.String("operation", "write"),
				attribute.String("store", database.StoreName),
			),
		)
	}
	return result, err
}

// QueryContext wraps the inner QueryContext with tracing and metrics.
func (database *InstrumentedDB) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return (&InstrumentedQueryer{
		Inner:       database.Inner,
		Tracer:      database.Tracer,
		Instruments: database.Instruments,
		StoreName:   database.StoreName,
	}).QueryContext(ctx, query, args...)
}

// InstrumentedQueryer wraps read queries with the Postgres query span and
// duration metric without exposing Exec or a raw SQL handle.
type InstrumentedQueryer struct {
	Inner       db.Queryer
	Tracer      trace.Tracer
	Instruments *telemetry.Instruments
	StoreName   string
}

var _ db.Queryer = (*InstrumentedQueryer)(nil)

// QueryContext wraps the inner QueryContext with tracing and metrics.
func (database *InstrumentedQueryer) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	start := time.Now()

	if database.Tracer != nil {
		var span trace.Span
		ctx, span = database.Tracer.Start(
			ctx, "postgres.query",
			trace.WithAttributes(
				attribute.String("db.system", "postgresql"),
				attribute.String("db.operation", "query"),
				attribute.String("eshu.store", database.StoreName),
			),
		)
		defer span.End()
		if summary := db.QuerySummaryFromContext(ctx); summary != "" {
			span.SetAttributes(attribute.String("db.query.summary", summary))
		}

		rows, err := database.Inner.QueryContext(ctx, query, args...)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		if database.Instruments != nil {
			database.Instruments.PostgresQueryDuration.Record(
				ctx, time.Since(start).Seconds(),
				metric.WithAttributes(
					attribute.String("operation", "read"),
					attribute.String("store", database.StoreName),
				),
			)
		}
		return rows, err
	}

	rows, err := database.Inner.QueryContext(ctx, query, args...)
	if database.Instruments != nil {
		database.Instruments.PostgresQueryDuration.Record(
			ctx, time.Since(start).Seconds(),
			metric.WithAttributes(
				attribute.String("operation", "read"),
				attribute.String("store", database.StoreName),
			),
		)
	}
	return rows, err
}
