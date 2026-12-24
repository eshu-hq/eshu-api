// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgutil_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/fake"
	"github.com/eshu-hq/eshu-api/internal/pgstore/pgutil"
	"github.com/eshu-hq/eshu-api/internal/telemetry"

	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type bareExecQueryer struct{}

func (bareExecQueryer) QueryContext(context.Context, string, ...any) (db.Rows, error) {
	return &fake.Rows{}, nil
}

func (bareExecQueryer) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, nil
}

type beginnerFakeDB struct {
	*fake.ExecQueryer
	beginCalls int
	beginErr   error
}

func (b *beginnerFakeDB) Begin(ctx context.Context) (db.Transaction, error) {
	b.beginCalls++
	if b.beginErr != nil {
		return nil, b.beginErr
	}
	return b.BeginReadOnlyRepeatableRead(ctx)
}

type connOnlyExecQueryer struct {
	bareExecQueryer
	connCalls int
	connErr   error
}

func (c *connOnlyExecQueryer) Conn(context.Context) (*sql.Conn, error) {
	c.connCalls++
	return nil, c.connErr
}

func collectQueryDurationCount(t *testing.T, reader *metric.ManualReader) uint64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	var count uint64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "eshu_dp_postgres_query_duration_seconds" {
				continue
			}
			hist, ok := m.Data.(metricdata.Histogram[float64])
			if !ok {
				t.Fatalf("expected Histogram data type, got %T", m.Data)
			}
			for _, dp := range hist.DataPoints {
				count += dp.Count
			}
		}
	}
	return count
}

func TestInstrumentedDBBeginWrapsTransactionWithMetrics(t *testing.T) {
	t.Parallel()

	var _ db.Beginner = (*pgutil.InstrumentedDB)(nil)
	var _ db.ReadOnlyRepeatableReadBeginner = (*pgutil.InstrumentedDB)(nil)

	inner := &beginnerFakeDB{
		ExecQueryer: &fake.ExecQueryer{
			QueryResponses: []fake.Rows{{Data: [][]any{{1}}}},
		},
	}
	reader := metric.NewManualReader()
	mp := metric.NewMeterProvider(metric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	inst, err := telemetry.NewInstruments(mp.Meter("test"))
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}

	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	idb := &pgutil.InstrumentedDB{
		Inner:       inner,
		Tracer:      tp.Tracer("test"),
		Instruments: inst,
		StoreName:   "identity_subjects",
	}

	ctx := context.Background()
	tx, err := idb.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin() error = %v", err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE t SET x = 1"); err != nil {
		t.Fatalf("tx.ExecContext() error = %v", err)
	}
	rows, err := tx.QueryContext(ctx, "SELECT 1")
	if err != nil {
		t.Fatalf("tx.QueryContext() error = %v", err)
	}
	_ = rows.Close()
	if err := tx.Commit(); err != nil {
		t.Fatalf("tx.Commit() error = %v", err)
	}
	if inner.beginCalls != 1 || inner.TransactionCommitCalls != 1 {
		t.Fatalf("inner beginCalls=%d commits=%d, want 1/1", inner.beginCalls, inner.TransactionCommitCalls)
	}
	if got := collectQueryDurationCount(t, reader); got != 2 {
		t.Fatalf("duration metric observations = %d, want 2", got)
	}
	if got := len(recorder.Ended()); got != 0 {
		t.Fatalf("transactional statements emitted %d spans, want 0", got)
	}
}

func TestInstrumentedDBBeginReadOnlyAndRollbackAndErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// Non-Beginner inner returns explicit error.
	bare := &pgutil.InstrumentedDB{Inner: bareExecQueryer{}, StoreName: "test"}
	if _, err := bare.Begin(ctx); err == nil {
		t.Fatal("Begin() error = nil for non-Beginner inner, want error")
	}
	if _, err := bare.BeginReadOnlyRepeatableRead(ctx); err == nil {
		t.Fatal("BeginReadOnlyRepeatableRead() error = nil for non-ReadOnlyRepeatableReadBeginner inner, want error")
	}
	if _, err := bare.Conn(ctx); err == nil {
		t.Fatal("Conn() error = nil for non-Conn inner, want error")
	}

	// Inner Begin error propagates.
	beginErr := errors.New("begin failed")
	failDB := &pgutil.InstrumentedDB{
		Inner: &beginnerFakeDB{
			ExecQueryer: &fake.ExecQueryer{BeginReadOnlyRepeatableReadErr: beginErr},
			beginErr:    beginErr,
		},
		StoreName: "test",
	}
	if _, err := failDB.Begin(ctx); !errors.Is(err, beginErr) {
		t.Fatalf("Begin() error = %v, want %v", err, beginErr)
	}
	if _, err := failDB.BeginReadOnlyRepeatableRead(ctx); !errors.Is(err, beginErr) {
		t.Fatalf("BeginReadOnlyRepeatableRead() error = %v, want %v", err, beginErr)
	}

	// ReadOnlyRepeatableRead with nil instruments still executes and rolls back cleanly.
	roFake := &fake.ExecQueryer{
		QueryResponses: []fake.Rows{{Data: [][]any{{1}}}},
	}
	roDB := &pgutil.InstrumentedDB{Inner: roFake, StoreName: "test"}
	tx, err := roDB.BeginReadOnlyRepeatableRead(ctx)
	if err != nil {
		t.Fatalf("BeginReadOnlyRepeatableRead() error = %v", err)
	}
	rows, err := tx.QueryContext(ctx, "SELECT 1")
	if err != nil {
		t.Fatalf("tx.QueryContext() error = %v", err)
	}
	_ = rows.Close()
	if err := tx.Rollback(); err != nil {
		t.Fatalf("tx.Rollback() error = %v", err)
	}
	if roFake.BeginReadOnlyRepeatableReadCalls != 1 || roFake.TransactionRollbackCalls != 1 {
		t.Fatalf("roFake begins=%d rollbacks=%d, want 1/1", roFake.BeginReadOnlyRepeatableReadCalls, roFake.TransactionRollbackCalls)
	}

	// Conn forwards to inner provider.
	connErr := errors.New("conn sentinel")
	connInner := &connOnlyExecQueryer{connErr: connErr}
	connDB := &pgutil.InstrumentedDB{Inner: connInner, StoreName: "test"}
	if _, err := connDB.Conn(ctx); !errors.Is(err, connErr) || connInner.connCalls != 1 {
		t.Fatalf("Conn() = (%v, calls=%d), want (%v, 1)", err, connInner.connCalls, connErr)
	}
}
