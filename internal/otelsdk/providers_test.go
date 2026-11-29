// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// TestNewMeterTail pins the zero-traffic tail: target_info carries the
// two service labels, the gather-error counter exports its zero
// baseline, and no exporter means no tracer provider.
func TestNewMeterTail(t *testing.T) {
	p, _ := newTestProviders(t, nil, nil)
	body := scrape(t, p)
	if !strings.Contains(body, `target_info{service_name="eshu-api",service_namespace="eshu"} 1`+"\n") {
		t.Fatalf("tail = %q, want the eshu-api target_info row", body)
	}
	if got := sampleValue(t, body, GatherErrorsMetric, `service_name="eshu-api"`, `service_namespace="eshu"`, `otel_scope_name="`+MeterScope+`"`); got != 0 {
		t.Fatalf("%s baseline = %v, want 0", GatherErrorsMetric, got)
	}
	if p.TracerProvider() != nil {
		t.Fatal("TracerProvider() without an exporter or endpoint is non-nil, want nil")
	}
	if p.MeterProvider() == nil {
		t.Fatal("MeterProvider() = nil, want the SDK provider")
	}
}

// TestNewReadsOnlyTraceEndpointEnv pins the env surface with no
// endpoint set: the two endpoint variables and nothing else (the
// protocol is read only once an endpoint asks for an exporter).
func TestNewReadsOnlyTraceEndpointEnv(t *testing.T) {
	var read []string
	_, err := New(context.Background(), Config{Getenv: func(key string) string {
		read = append(read, key)
		return ""
	}})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	sort.Strings(read)
	if got := strings.Join(read, ","); got != EndpointEnv+","+TracesEndpointEnv {
		t.Fatalf("New() read %s, want only the two endpoint variables", got)
	}
}

// TestNewNilGetenvAndLogger pins the zero Config: no environment, no
// logger, and still a working meter tail.
func TestNewNilGetenvAndLogger(t *testing.T) {
	p, err := New(context.Background(), Config{})
	if err != nil {
		t.Fatalf("New(zero Config) = %v", err)
	}
	defer func() { _ = p.Shutdown(context.Background()) }()
	if !strings.Contains(scrape(t, p), "target_info{") {
		t.Fatal("zero Config tail has no target_info")
	}
}

// TestShutdownFlushesEndedSpan pins the drain flush: a span ended
// before Shutdown reaches the exporter by the time Shutdown returns,
// even though the batcher's own timer has not fired.
func TestShutdownFlushesEndedSpan(t *testing.T) {
	exp := newRecordingExporter()
	p, _ := newTestProviders(t, nil, exp)
	tp := p.TracerProvider()
	if tp == nil {
		t.Fatal("TracerProvider() with an injected exporter = nil")
	}
	_, span := tp.Tracer("otelsdk-test").Start(context.Background(), "flush-me")
	span.End()
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	spans := exp.GetSpans()
	if len(spans) != 1 || spans[0].Name != "flush-me" {
		t.Fatalf("exported spans after Shutdown = %v, want the one ended span", spans)
	}
	if got := spans[0].Resource.Attributes(); len(got) != 2 {
		t.Fatalf("span resource = %v, want exactly service.name and service.namespace", got)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("second Shutdown() = %v, want the first result again", err)
	}
	if got := scrape(t, p); got != "" {
		t.Fatalf("tail after Shutdown = %q, want empty", got)
	}
}

// TestShutdownBoundedByContext pins the drain bound: an exporter that
// never returns cannot hold Shutdown past its context.
func TestShutdownBoundedByContext(t *testing.T) {
	exp := &blockingExporter{release: make(chan struct{})}
	defer close(exp.release)
	p, err := New(context.Background(), Config{SpanExporter: exp})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	_, span := p.TracerProvider().Tracer("otelsdk-test").Start(context.Background(), "stuck")
	span.End()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = p.Shutdown(ctx)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Shutdown() took %s past a 100ms context", elapsed)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() = %v, want the context deadline", err)
	}
}

// TestNewOTLPEndpointBuildsTracer pins the env-configured exporter: an
// endpoint (either spelling) builds the gRPC exporter without dialing,
// and a dead collector cannot hold Shutdown past its context.
func TestNewOTLPEndpointBuildsTracer(t *testing.T) {
	for _, key := range []string{EndpointEnv, TracesEndpointEnv} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "http://127.0.0.1:1")
			p, err := New(context.Background(), Config{Getenv: envMap(map[string]string{key: "http://127.0.0.1:1", ProtocolEnv: "grpc"})})
			if err != nil {
				t.Fatalf("New() endpoint %s = %v", key, err)
			}
			if p.TracerProvider() == nil {
				t.Fatalf("New() endpoint %s built no tracer provider", key)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			start := time.Now()
			_ = p.Shutdown(ctx)
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Fatalf("Shutdown() against a dead collector took %s", elapsed)
			}
		})
	}
}

// TestNewRefusesNonGRPCProtocol pins the protocol refusal: the trace
// exporter speaks gRPC only and never reads the protocol variable, so
// a deployment that asks for http/protobuf refuses the boot instead of
// silently exporting over gRPC. The signal-specific variable wins.
func TestNewRefusesNonGRPCProtocol(t *testing.T) {
	cases := map[string]struct {
		vars    map[string]string
		wantErr string
	}{
		"generic http":            {map[string]string{EndpointEnv: "http://c:4318", ProtocolEnv: "http/protobuf"}, ProtocolEnv},
		"traces http":             {map[string]string{TracesEndpointEnv: "http://c:4318", TracesProtocolEnv: "http/json"}, TracesProtocolEnv},
		"traces overrides grpc":   {map[string]string{EndpointEnv: "http://c:4317", ProtocolEnv: "grpc", TracesProtocolEnv: "http/protobuf"}, TracesProtocolEnv},
		"traces grpc wins":        {map[string]string{EndpointEnv: "http://c:4317", ProtocolEnv: "http/protobuf", TracesProtocolEnv: "grpc"}, ""},
		"protocol without target": {map[string]string{ProtocolEnv: "http/protobuf"}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p, err := New(context.Background(), Config{Getenv: envMap(tc.vars)})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("New() = %v, want providers", err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = p.Shutdown(ctx)
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "grpc") {
				t.Fatalf("New() = %v, want a refusal naming %s and grpc", err, tc.wantErr)
			}
			if p != nil {
				t.Fatalf("New() refusal returned providers %v", p)
			}
		})
	}
}

// brokenCollector fails every gather twice, the way instruments with a
// label collision do; the second error text is oversized.
type brokenCollector struct{ desc *prometheus.Desc }

func (c brokenCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }

func (c brokenCollector) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.NewInvalidMetric(c.desc, errors.New("duplicate label names"))
	ch <- prometheus.NewInvalidMetric(c.desc, errors.New(strings.Repeat("x", 2*gatherErrorLogLimit)))
}

// TestWriteMetricsGatherError pins the partial scrape: the failing
// family is dropped, every healthy family is still written, the
// failure is logged at ERROR with bounded text, and the counter moves
// by the number of failures.
func TestWriteMetricsGatherError(t *testing.T) {
	p, logs := newTestProviders(t, nil, nil)
	p.registry.MustRegister(brokenCollector{desc: prometheus.NewDesc("broken_metric", "broken", nil, nil)})
	first := scrape(t, p)
	if !strings.Contains(first, "target_info{") || strings.Contains(first, "broken_metric") {
		t.Fatalf("scrape with a broken family = %q, want healthy families only", first)
	}
	got := logs.String()
	if !strings.Contains(got, "level=ERROR") || !strings.Contains(got, "broken_metric") || !strings.Contains(got, "error_count=2") {
		t.Fatalf("logs = %q, want one ERROR naming the failing family and both failures", got)
	}
	if !strings.Contains(got, "...(truncated)") || len(got) > 3*gatherErrorLogLimit {
		t.Fatalf("log line is %d bytes, want the error text capped at %d", len(got), gatherErrorLogLimit)
	}
	if got := sampleValue(t, scrape(t, p), GatherErrorsMetric); got != 2 {
		t.Fatalf("%s after one failed scrape = %v, want 2", GatherErrorsMetric, got)
	}
}

// TestWriteMetricsSingleWrite pins the one-Write contract, so a slow
// client sees the tail whole or not at all.
func TestWriteMetricsSingleWrite(t *testing.T) {
	p, _ := newTestProviders(t, nil, nil)
	w := &countingWriter{}
	p.WriteMetrics(w)
	if w.writes != 1 || w.n == 0 {
		t.Fatalf("WriteMetrics made %d writes of %d bytes, want one non-empty write", w.writes, w.n)
	}
}

type countingWriter struct{ writes, n int }

func (w *countingWriter) Write(b []byte) (int, error) {
	w.writes++
	w.n += len(b)
	return len(b), nil
}

var _ io.Writer = (*countingWriter)(nil)
