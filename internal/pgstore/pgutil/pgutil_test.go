// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgutil_test

import (
	"context"
	"errors"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/fake"
	"github.com/eshu-hq/eshu-api/internal/pgstore/pgutil"
	"github.com/eshu-hq/eshu-api/internal/telemetry"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestSQLDBNilConnAndReadStore(t *testing.T) {
	t.Parallel()
	if _, err := (pgutil.SQLDB{}).Conn(context.Background()); err == nil {
		t.Fatal("expected error from SQLDB{}.Conn(ctx)")
	}
	if got := pgutil.NewSQLReadStore(nil); got != nil {
		t.Fatalf("NewSQLReadStore(nil) = %v, want nil", got)
	}
}

func TestInstrumentedDBAndQueryer(t *testing.T) {
	t.Parallel()
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	mp := sdkmetric.NewMeterProvider()
	defer func() { _ = mp.Shutdown(context.Background()) }()
	inst, err := telemetry.NewInstruments(mp.Meter("test"))
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}

	fakeDB := &fake.ExecQueryer{
		QueryResponses: []fake.Rows{{Data: [][]any{{1}}}, {Data: [][]any{{2}}}},
	}
	idb := &pgutil.InstrumentedDB{
		Inner:       fakeDB,
		Tracer:      tp.Tracer("test"),
		Instruments: inst,
		StoreName:   "auth",
	}
	if _, err := idb.ExecContext(context.Background(), "UPDATE t SET x=1"); err != nil {
		t.Fatalf("ExecContext: %v", err)
	}
	ctx := db.WithQuerySummary(context.Background(), "auth.lookup")
	rows, err := idb.QueryContext(ctx, "SELECT 1")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	_ = rows.Close()

	// Without tracer, both paths still execute and record metrics.
	idbNoTrace := &pgutil.InstrumentedDB{
		Inner:       fakeDB,
		Instruments: inst,
		StoreName:   "auth",
	}
	if _, err := idbNoTrace.ExecContext(context.Background(), "UPDATE t SET x=2"); err != nil {
		t.Fatalf("ExecContext (no tracer): %v", err)
	}
	rows2, err := idbNoTrace.QueryContext(context.Background(), "SELECT 2")
	if err != nil {
		t.Fatalf("QueryContext (no tracer): %v", err)
	}
	_ = rows2.Close()

	// Error paths record error on span.
	boom := errors.New("boom")
	errDB := &pgutil.InstrumentedDB{
		Inner: &fake.ExecQueryer{
			ExecErrors:     []error{boom},
			QueryResponses: []fake.Rows{{FailWith: boom}},
		},
		Tracer:      tp.Tracer("test"),
		Instruments: inst,
		StoreName:   "auth",
	}
	if _, err := errDB.ExecContext(context.Background(), "UPDATE x"); !errors.Is(err, boom) {
		t.Fatalf("expected boom, got %v", err)
	}
	if _, err := errDB.QueryContext(context.Background(), "SELECT x"); !errors.Is(err, boom) {
		t.Fatalf("expected boom, got %v", err)
	}
}
