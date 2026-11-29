// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"bytes"
	"context"
	"database/sql/driver"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// envMap is a getenv over a fixed map.
func envMap(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

// recordingExporter keeps every exported span past Shutdown:
// tracetest.InMemoryExporter resets itself on Shutdown, which would
// hide the flush this package promises.
type recordingExporter struct{ *tracetest.InMemoryExporter }

func newRecordingExporter() *recordingExporter {
	return &recordingExporter{tracetest.NewInMemoryExporter()}
}

func (*recordingExporter) Shutdown(context.Context) error { return nil }

// blockingExporter never returns from an export or a shutdown until
// release is closed, ignoring its context: the worst-case dead
// collector.
type blockingExporter struct{ release chan struct{} }

func (e *blockingExporter) ExportSpans(context.Context, []sdktrace.ReadOnlySpan) error {
	<-e.release
	return nil
}

func (e *blockingExporter) Shutdown(context.Context) error {
	<-e.release
	return nil
}

// newTestProviders builds providers over env with a captured log and
// shuts them down when the test ends.
func newTestProviders(t *testing.T, vars map[string]string, exporter sdktrace.SpanExporter) (*Providers, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	p, err := New(context.Background(), Config{
		Getenv:       envMap(vars),
		Logger:       slog.New(slog.NewTextHandler(&logs, nil)),
		SpanExporter: exporter,
	})
	if err != nil {
		t.Fatalf("New() = %v, want providers", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.Shutdown(ctx)
	})
	return p, &logs
}

// scrape returns one WriteMetrics body.
func scrape(t *testing.T, p *Providers) string {
	t.Helper()
	var out bytes.Buffer
	p.WriteMetrics(&out)
	return out.String()
}

// sampleValue returns the value of the one sample of family name whose
// label set contains every label in want, or fails.
func sampleValue(t *testing.T, body, name string, want ...string) float64 {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, name+"{") {
			continue
		}
		labels, value, ok := strings.Cut(line, "} ")
		if !ok {
			continue
		}
		matched := true
		for _, label := range want {
			if !strings.Contains(labels, label) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			t.Fatalf("sample %q value: %v", line, err)
		}
		return v
	}
	t.Fatalf("no %s sample with labels %v in:\n%s", name, want, body)
	return 0
}

// fakeDriver is a database/sql driver whose connections do nothing.
// refuse makes every dial fail the way a dead primary does.
type fakeDriver struct{ refuse bool }

type fakeConnector struct{ d fakeDriver }

func (c fakeConnector) Connect(context.Context) (driver.Conn, error) {
	if c.d.refuse {
		return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
	}
	return fakeConn{}, nil
}

func (c fakeConnector) Driver() driver.Driver { return c.d }

func (d fakeDriver) Open(string) (driver.Conn, error) {
	return fakeConnector{d}.Connect(context.Background())
}

type fakeConn struct{}

func (fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fakeConn: no statements")
}
func (fakeConn) Close() error              { return nil }
func (fakeConn) Begin() (driver.Tx, error) { return nil, errors.New("fakeConn: no transactions") }
