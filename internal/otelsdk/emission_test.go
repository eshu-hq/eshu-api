// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"go.opentelemetry.io/otel"
)

// TestLibraryStoreEmitsThroughProviders pins the point of issue #513:
// with Instruments built from this meter provider and this tracer
// provider installed as the otel global, a coreserve store call emits a
// span and an eshu_dp_ series, here over a pool whose every dial is
// refused (no live database needed).
func TestLibraryStoreEmitsThroughProviders(t *testing.T) {
	exp := newRecordingExporter()
	p, _ := newTestProviders(t, nil, exp)
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(p.TracerProvider())
	t.Cleanup(func() { otel.SetTracerProvider(prev) })

	instruments, err := coreserve.NewInstruments(p.MeterProvider())
	if err != nil || instruments == nil {
		t.Fatalf("NewInstruments() = %v, %v; want instruments", instruments, err)
	}
	db := sql.OpenDB(fakeConnector{d: fakeDriver{refuse: true}})
	t.Cleanup(func() { _ = db.Close() })
	resolver := coreserve.NewBrowserSessionResolver(db, instruments)
	if resolver == nil {
		t.Fatal("NewBrowserSessionResolver() = nil over a non-nil db")
	}
	if _, ok, err := resolver.ResolveBrowserSession(context.Background(), "session-hash", "csrf-hash", false, time.Now()); err == nil || ok {
		t.Fatalf("ResolveBrowserSession() over a refusing pool = ok %v, err %v; want the dial error", ok, err)
	}

	body := scrape(t, p)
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
