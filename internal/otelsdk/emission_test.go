// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk_test

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/internal/auth"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

type refusingDriver struct{}

func (refusingDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
}

type refusingConnector struct{}

func (refusingConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
}

func (refusingConnector) Driver() driver.Driver { return refusingDriver{} }

type recordingExporter struct{ *tracetest.InMemoryExporter }

func (*recordingExporter) Shutdown(context.Context) error { return nil }

// TestLibraryStoreEmitsThroughProviders pins the point of issue #513:
// with Instruments built from this meter provider and this tracer
// provider installed as the otel global, a local store call emits a
// span and an eshu_dp_ series, here over a pool whose every dial is
// refused (no live database needed).
func TestLibraryStoreEmitsThroughProviders(t *testing.T) {
	exp := &recordingExporter{tracetest.NewInMemoryExporter()}
	var logs bytes.Buffer
	p, err := otelsdk.New(context.Background(), otelsdk.Config{
		Getenv:       func(string) string { return "" },
		Logger:       slog.New(slog.NewTextHandler(&logs, nil)),
		SpanExporter: exp,
	})
	if err != nil {
		t.Fatalf("otelsdk.New() = %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.Shutdown(ctx)
	})
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(p.TracerProvider())
	t.Cleanup(func() { otel.SetTracerProvider(prev) })

	instruments, err := telemetry.NewInstruments(p.MeterProvider().Meter(telemetry.DefaultSignalName))
	if err != nil || instruments == nil {
		t.Fatalf("NewInstruments() = %v, %v; want instruments", instruments, err)
	}
	db := sql.OpenDB(refusingConnector{})
	t.Cleanup(func() { _ = db.Close() })
	resolver := auth.NewBrowserSessionResolver(db, instruments)
	if resolver == nil {
		t.Fatal("NewBrowserSessionResolver() = nil over a non-nil db")
	}
	if _, ok, err := resolver.ResolveBrowserSession(context.Background(), "session-hash", "csrf-hash", false, time.Now()); err == nil || ok {
		t.Fatalf("ResolveBrowserSession() over a refusing pool = ok %v, err %v; want the dial error", ok, err)
	}

	var out bytes.Buffer
	p.WriteMetrics(&out)
	body := out.String()
	if !strings.Contains(body, "eshu_dp_postgres_query_duration_seconds_count{") {
		t.Fatalf("tail has no eshu_dp_postgres_query_duration_seconds row after a store call:\n%s", body)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	spans := exp.GetSpans()
	if len(spans) == 0 {
		t.Fatal("no span exported from the library store call")
	}
	for _, span := range spans {
		if strings.HasPrefix(span.Name, "postgres.") {
			return
		}
	}
	t.Fatalf("exported spans %v, want a postgres.* store span", spans)
}
