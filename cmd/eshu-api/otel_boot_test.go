// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// Issue #513: with auth compute lane on, the boot builds the OTEL
// providers, hands their Instruments to the library wiring, appends
// their registry to GET /metrics, and shuts them down first on drain.
// Flag off, none of it exists.

// metricsGolden is the base-commit flag-OFF /metrics body.
const metricsGolden = "../../api/testdata/metrics_flag_off.golden"

// shutdownLibraryAuth shuts down the telemetry a flag-ON test built.
func shutdownLibraryAuth(t *testing.T, lib *libraryAuth) {
	t.Helper()
	if lib == nil || lib.telemetry == nil {
		return
	}
	t.Cleanup(func() { lib.telemetry.shutdown(context.Background()) })
}

// restoreOtelGlobal puts the otel global tracer provider back.
func restoreOtelGlobal(t *testing.T) {
	t.Helper()
	prev := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
}

// bootFlag clears the pool DSNs for one build.
func bootFlag(t *testing.T, _ bool) {
	t.Helper()
	t.Setenv(pgpools.ReadDSNEnv, "")
	t.Setenv(pgpools.AuthWriteDSNEnv, "")
	t.Setenv(pgpools.AdminWriteDSNEnv, "")
	t.Setenv(pgpools.AuditWriteDSNEnv, "")
	t.Setenv(api.BootstrapModeEnvVar, "")
	t.Setenv(otelsdk.EndpointEnv, "")
	t.Setenv(otelsdk.TracesEndpointEnv, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
}

func getMetrics(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", rec.Code)
	}
	return rec.Body.String()
}

// typeNames returns the family names a text exposition declares.
func typeNames(body string) map[string]bool {
	names := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		if rest, ok := strings.CutPrefix(line, "# TYPE "); ok {
			name, _, _ := strings.Cut(rest, " ")
			names[name] = true
		}
	}
	return names
}

// TestBootFlagOffMetricsGolden pins the zero-DSN boot: the hand-rolled
// /metrics prefix equals the base golden, no DB/graph pool opens, and
// without an OTLP endpoint the otel global tracer is untouched.
func TestBootFlagOffMetricsGolden(t *testing.T) {
	bootFlag(t, false)
	want, err := os.ReadFile(metricsGolden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	prev := otel.GetTracerProvider()
	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })
	if got := getMetrics(t, b.handler); !strings.HasPrefix(got, string(want)) {
		t.Fatalf("zero-DSN GET /metrics does not start with the golden:\n%s", got)
	}
	if len(b.pools) != 0 {
		t.Fatalf("zero-DSN pools = %d, want 0", len(b.pools))
	}
	if otel.GetTracerProvider() != prev {
		t.Fatal("no-endpoint boot replaced the otel global tracer provider")
	}
}

// TestBootFlagOnAppendsOTELTail pins the flag-ON boot: the hand-rolled
// bytes are untouched, the OTEL tail follows them with target_info and
// the library's eshu_dp_ families, no family is declared twice, the
// library has non-nil Instruments, and the telemetry closes first.
func TestBootFlagOnAppendsOTELTail(t *testing.T) {
	bootFlag(t, true)
	restoreOtelGlobal(t)
	want, err := os.ReadFile(metricsGolden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })
	body := getMetrics(t, b.handler)
	tail, ok := strings.CutPrefix(body, string(want))
	if !ok {
		t.Fatalf("flag-on GET /metrics does not start with the golden:\n%s", body)
	}
	if !strings.Contains(tail, `target_info{service_name="eshu-api",service_namespace="eshu"} 1`) {
		t.Fatalf("tail = %q, want the eshu-api target_info row", tail)
	}
	if !strings.Contains(tail, "# TYPE eshu_dp_") {
		t.Fatalf("tail declares no eshu_dp_ family:\n%s", tail)
	}
	head := typeNames(string(want))
	for name := range typeNames(tail) {
		if head[name] {
			t.Errorf("family %s is declared in both the hand-rolled body and the OTEL tail", name)
		}
	}
	if b.libraryAuth == nil || b.libraryAuth.telemetry == nil || b.libraryAuth.telemetry.instruments == nil {
		t.Fatalf("flag-on library auth = %+v, want non-nil Instruments", b.libraryAuth)
	}
	// The wiring holds the same Instruments: LocalIdentity is the one
	// handler that exports the field the builder copies them into.
	if got := b.libraryAuth.wiring.LocalIdentity.Instruments; got != b.libraryAuth.telemetry.instruments {
		t.Fatalf("library wiring Instruments = %p, want the boot's %p", got, b.libraryAuth.telemetry.instruments)
	}
	closers := b.closers()
	if len(closers) != len(b.pools)+1 || closers[0].name != otelProvidersCloser {
		t.Fatalf("flag-on closers = %v, want %s first then the pools", closers, otelProvidersCloser)
	}
}

// blockingSpanExporter never returns from an export or a shutdown
// until release is closed: the worst-case dead collector.
type blockingSpanExporter struct{ release chan struct{} }

func (e *blockingSpanExporter) ExportSpans(context.Context, []sdktrace.ReadOnlySpan) error {
	<-e.release
	return nil
}

func (e *blockingSpanExporter) Shutdown(context.Context) error {
	<-e.release
	return nil
}

// TestBootMetricsTailHTTPDurationOnlyAfterAPIRequest pins review
// finding F3 (c) on issue #943 at the production boot: with the OTEL
// providers installed, the HTTP server histogram appears on GET
// /metrics only after an instrumented API request. Probe-only
// traffic (including the scrape itself) never mints the series, so
// the flag-off golden prefix stays exact.
func TestBootMetricsTailHTTPDurationOnlyAfterAPIRequest(t *testing.T) {
	bootFlag(t, true)
	restoreOtelGlobal(t)
	prevMeter := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(prevMeter) })
	want, err := os.ReadFile(metricsGolden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })

	const series = "http_server_request_duration_seconds"
	if body := getMetrics(t, b.handler); strings.Contains(body, series) {
		t.Fatalf("GET /metrics before any API request already carries %s:\n%s", series, body)
	} else if !strings.HasPrefix(body, string(want)) {
		t.Fatalf("GET /metrics before any API request lost the golden prefix:\n%s", body)
	}
	for _, path := range []string{"/health", "/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
	}
	if body := getMetrics(t, b.handler); strings.Contains(body, series) {
		t.Fatalf("probe-only traffic minted %s:\n%s", series, body)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/work-items/query", strings.NewReader(`{"limit":1}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST work-items/query = %d, want the local 503", rec.Code)
	}
	body := getMetrics(t, b.handler)
	if !strings.Contains(body, "# TYPE "+series+" histogram") {
		t.Fatalf("GET /metrics after the API request carries no %s family:\n%s", series, body)
	}
	if !strings.Contains(body, `http_route="/api/v0/admin/work-items/query"`) {
		t.Fatalf("GET /metrics carries no bounded http_route label for the API request:\n%s", body)
	}

	// The /api/v1/* spelling lands on the same bounded series (F1):
	// the alias rewrite must not mint a route-less point.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/work-items/query", strings.NewReader(`{"limit":1}`))
	req.Header.Set("Authorization", "Bearer key")
	rec = httptest.NewRecorder()
	b.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST /api/v1/admin/work-items/query = %d, want the local 503", rec.Code)
	}
	body = getMetrics(t, b.handler)
	countLine := ""
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, series+"_count{") && strings.Contains(line, `http_route="/api/v0/admin/work-items/query"`) {
			countLine = line
		}
		if strings.HasPrefix(line, series+"_count{") && !strings.Contains(line, "http_route=") {
			t.Fatalf("the v1 request minted a route-less %s series: %s", series, line)
		}
	}
	if !strings.HasSuffix(countLine, "} 2") {
		t.Fatalf("routed %s count line = %q, want both the v0 and v1 requests counted", series, countLine)
	}
}

// TestTelemetryCloserSubBound pins the drain order and bound: a stuck
// collector holds the telemetry close for its own sub-bound only, and
// every pool after it still closes inside the shared bound.
func TestTelemetryCloserSubBound(t *testing.T) {
	exp := &blockingSpanExporter{release: make(chan struct{})}
	defer close(exp.release)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	p, err := otelsdk.New(context.Background(), otelsdk.Config{SpanExporter: exp})
	if err != nil {
		t.Fatalf("otelsdk.New() = %v", err)
	}
	tel, err := telemetryFrom(p, log)
	if err != nil {
		t.Fatalf("telemetryFrom() = %v", err)
	}
	_, span := p.TracerProvider().Tracer("boot-test").Start(context.Background(), "stuck")
	span.End()
	var adminClosed atomic.Int32
	b := &boot{libraryAuth: &libraryAuth{telemetry: tel}}
	b.opened("admin_read", func(context.Context) { adminClosed.Add(1) })
	start := time.Now()
	closePools(b.closers(), poolCloseTimeout, log)
	elapsed := time.Since(start)
	if elapsed < otelShutdownTimeout || elapsed >= poolCloseTimeout {
		t.Fatalf("closers took %s, want the %s sub-bound, under the %s bound", elapsed, otelShutdownTimeout, poolCloseTimeout)
	}
	if adminClosed.Load() != 1 {
		t.Fatal("admin_read never closed behind a stuck telemetry shutdown")
	}
	if strings.Contains(logs.String(), "pool close timed out") {
		t.Fatalf("logs = %q, want no pool timeout", logs.String())
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "reason=deadline") {
		t.Fatalf("logs = %q, want one WARN with reason=deadline", logs.String())
	}
}

// TestBuildLibraryAuthRefusalShutsDownTelemetry pins the unwind: a DEK
// refusal after the providers were built shuts them down and leaves
// the otel global untouched, even with a trace endpoint configured.
func TestBuildLibraryAuthRefusalShutsDownTelemetry(t *testing.T) {
	restoreOtelGlobal(t)
	prev := otel.GetTracerProvider()
	var built *telemetry
	orig := telemetryBuilder
	telemetryBuilder = func(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
		tel, err := orig(getenv, log)
		built = tel
		return tel, err
	}
	t.Cleanup(func() { telemetryBuilder = orig })
	_, _, err := applyLibraryAuth(t, bootEnv(map[string]string{
		otelsdk.EndpointEnv:        "http://127.0.0.1:1",
		"ESHU_AUTH_SECRET_ENC_KEY": "not-base64!",
	}))
	if err == nil || !strings.Contains(err.Error(), "configure provider secret keyring") {
		t.Fatalf("applyAuthCompute() = %v, want the DEK refusal", err)
	}
	if built == nil || built.providers.TracerProvider() == nil {
		t.Fatal("telemetry was not built before the wiring refused")
	}
	var after bytes.Buffer
	built.providers.WriteMetrics(&after)
	if after.Len() != 0 {
		t.Fatalf("providers still gather after the refusal: %q", after.String())
	}
	if otel.GetTracerProvider() != prev {
		t.Fatal("refused boot replaced the otel global tracer provider")
	}
}

// TestBuildLibraryAuthInstallsTracerGlobal pins the success path with a
// trace endpoint: the otel global becomes the built provider, so the
// library's global-tracer spans reach the exporter.
func TestBuildLibraryAuthInstallsTracerGlobal(t *testing.T) {
	restoreOtelGlobal(t)
	lib, logs, err := applyLibraryAuth(t, bootEnv(map[string]string{
		otelsdk.EndpointEnv:        "http://127.0.0.1:1",
		"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t),
	}))
	if err != nil {
		t.Fatalf("applyAuthCompute() = %v", err)
	}
	shutdownLibraryAuth(t, lib)
	tp := lib.telemetry.providers.TracerProvider()
	if tp == nil || otel.GetTracerProvider() != tp {
		t.Fatal("flag-on boot with an endpoint did not install its tracer provider as the otel global")
	}
	if !strings.Contains(logs, "trace_export=true") {
		t.Fatalf("logs = %q, want trace_export=true on the wiring line", logs)
	}
}

// TestInstallGlobalsWithoutTracer pins the no-endpoint install: the
// otel global tracer stays as it was, the standard W3C propagator is
// installed anyway (issue #943, so inbound traceparent still stitches
// when a tracer provider is configured later), and SDK errors log at
// WARN.
func TestInstallGlobalsWithoutTracer(t *testing.T) {
	restoreOtelGlobal(t)
	prevProp := otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTextMapPropagator(prevProp) })
	prev := otel.GetTracerProvider()
	var logs bytes.Buffer
	p, err := otelsdk.New(context.Background(), otelsdk.Config{})
	if err != nil {
		t.Fatalf("otelsdk.New() = %v", err)
	}
	tel, err := telemetryFrom(p, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("telemetryFrom() = %v", err)
	}
	t.Cleanup(func() { tel.shutdown(context.Background()) })
	tel.installGlobals()
	if otel.GetTracerProvider() != prev {
		t.Fatal("installGlobals without a tracer provider replaced the otel global")
	}
	fields := otel.GetTextMapPropagator().Fields()
	for _, want := range []string{"traceparent", "tracestate", "baggage"} {
		if !slices.Contains(fields, want) {
			t.Fatalf("installGlobals propagator fields = %v, want %q present", fields, want)
		}
	}
	otel.Handle(errors.New("collector unavailable"))
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "eshu-api otel sdk error") {
		t.Fatalf("logs = %q, want the SDK error at WARN", logs.String())
	}
}

// TestApplyAuthComputeRefusesTraceProtocol pins the protocol refusal at
// boot: it names the compute flag and the protocol variable.
func TestApplyAuthComputeRefusesTraceProtocol(t *testing.T) {
	restoreOtelGlobal(t)
	_, _, err := applyLibraryAuth(t, bootEnv(map[string]string{
		otelsdk.EndpointEnv:        "http://collector:4318",
		otelsdk.ProtocolEnv:        "http/protobuf",
		"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t),
	}))
	if err == nil || !strings.Contains(err.Error(), otelsdk.ProtocolEnv) {
		t.Fatalf("applyAuthCompute() = %v, want a refusal naming %s", err, otelsdk.ProtocolEnv)
	}
}

// orderLog records closer events from the goroutine closePools runs.
type orderLog struct {
	mu     sync.Mutex
	events []string
}

func (o *orderLog) add(e string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, e)
}

func (o *orderLog) snapshot() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.events...)
}

// recordingSpanExporter logs its span batches and its shutdown into
// the shared order log, so the telemetry flush is visible next to the
// pool closers.
type recordingSpanExporter struct{ order *orderLog }

func (e *recordingSpanExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	for range spans {
		e.order.add("telemetry:flushed_span")
	}
	return nil
}

func (e *recordingSpanExporter) Shutdown(context.Context) error {
	e.order.add("telemetry:shutdown")
	return nil
}

// TestClosersRunTelemetryBeforeBlockingPools pins the closer order with
// real pools behind the telemetry: the OTEL providers close and flush
// their queued span before any pool closer starts, and a pool closer
// that blocks until the shared deadline cannot starve that flush.
func TestClosersRunTelemetryBeforeBlockingPools(t *testing.T) {
	order := &orderLog{}
	p, err := otelsdk.New(context.Background(), otelsdk.Config{SpanExporter: &recordingSpanExporter{order: order}})
	if err != nil {
		t.Fatalf("otelsdk.New() = %v", err)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	tel, err := telemetryFrom(p, log)
	if err != nil {
		t.Fatalf("telemetryFrom() = %v", err)
	}
	_, span := p.TracerProvider().Tracer("boot-test").Start(context.Background(), "queued")
	span.End()

	b := &boot{libraryAuth: &libraryAuth{telemetry: tel}}
	// opened prepends, so admin_read (opened last) closes first and
	// blocks until the shared deadline; graph_read sits behind it.
	b.opened("graph_read", func(context.Context) { order.add("pool:graph_read") })
	b.opened("admin_read", func(ctx context.Context) {
		order.add("pool:admin_read:start")
		<-ctx.Done()
	})

	closePools(b.closers(), 300*time.Millisecond, log)

	got := order.snapshot()
	if len(got) < 3 || got[0] != "telemetry:flushed_span" || got[1] != "telemetry:shutdown" {
		t.Fatalf("closer events = %v, want the telemetry flush and shutdown before any pool closer", got)
	}
	if got[2] != "pool:admin_read:start" {
		t.Fatalf("closer events = %v, want the first pool closer after the telemetry", got)
	}
	// Whether the pool behind the blocker is also reported as timed out
	// races with the blocker's own return, so only the telemetry is pinned.
	if strings.Contains(logs.String(), "pool="+otelProvidersCloser) {
		t.Fatalf("logs = %q, want no timeout reported for the telemetry closer", logs.String())
	}
}
