// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

func g2PureClearOtherComputeEnvs(t *testing.T) {
	t.Helper()
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_COMPUTE", "")
	t.Setenv(api.AuthComputeEnvVar, "")
	t.Setenv(otelsdk.EndpointEnv, "")
	t.Setenv(otelsdk.TracesEndpointEnv, "")
	t.Setenv(otelsdk.ProtocolEnv, "")
	t.Setenv(otelsdk.TracesProtocolEnv, "")
}

func TestG2PureBootAppendsOTELTail(t *testing.T) {
	g2PureClearOtherComputeEnvs(t)
	restoreOtelGlobal(t)
	prev := otel.GetTracerProvider()
	t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
	t.Setenv(api.VisualizationsComputeEnvVar, "")

	want, err := os.ReadFile(metricsGolden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	srv := newServer("https://core:8443", "secret-key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })

	body := getMetrics(t, b.handler)
	tail, ok := strings.CutPrefix(body, string(want))
	if !ok {
		t.Fatalf("g2-pure flag-on GET /metrics does not start with golden:\n%s", body)
	}
	if !strings.Contains(tail, `target_info{service_name="eshu-api",service_namespace="eshu"} 1`) {
		t.Fatalf("tail = %q, want target_info row", tail)
	}
	if !strings.Contains(tail, "# TYPE eshu_dp_") {
		t.Fatalf("tail lacks eshu_dp_ families:\n%s", tail)
	}
	head := typeNames(string(want))
	for name := range typeNames(tail) {
		if head[name] {
			t.Errorf("family %s declared in both hand-rolled body and OTEL tail", name)
		}
	}
	closers := b.closers()
	if len(closers) != 1 || closers[0].name != otelProvidersCloser {
		t.Fatalf("closers = %v, want single %s closer", closers, otelProvidersCloser)
	}
	if otel.GetTracerProvider() != prev {
		t.Fatal("g2-pure boot without OTLP endpoint replaced the otel global tracer provider")
	}
}

func TestG2PureBootInstallsTracerGlobalAndExportsLibrarySpans(t *testing.T) {
	g2PureClearOtherComputeEnvs(t)
	restoreOtelGlobal(t)

	exp := tracetest.NewInMemoryExporter()
	orig := telemetryBuilder
	telemetryBuilder = func(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
		p, err := otelsdk.New(context.Background(), otelsdk.Config{Getenv: getenv, Logger: log, SpanExporter: exp})
		if err != nil {
			return nil, err
		}
		return telemetryFrom(p, log)
	}
	t.Cleanup(func() { telemetryBuilder = orig })

	t.Setenv(api.SurfaceInventoryComputeEnvVar, "")
	t.Setenv(api.VisualizationsComputeEnvVar, "true")

	srv := newServer("https://core:8443", "secret-key", slog.New(slog.DiscardHandler))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })

	if b.g2PureTel == nil || b.g2PureTel.providers.TracerProvider() == nil {
		t.Fatalf("g2PureTel = %+v, want built tracer provider", b.g2PureTel)
	}
	tp := b.g2PureTel.providers.TracerProvider()
	if otel.GetTracerProvider() != tp {
		t.Fatal("g2-pure boot did not install its tracer provider as the otel global")
	}

	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, g2PureAuthedReq(http.MethodPost, "/api/v0/visualizations/derive", `{"view":"service_story"}`, "secret-key"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if err := tp.ForceFlush(context.Background()); err != nil {
		t.Fatalf("ForceFlush: %v", err)
	}
	var found bool
	for _, sp := range exp.GetSpans() {
		if sp.Name == "eshu-api.library.local" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("exported spans = %+v, want eshu-api.library.local span", exp.GetSpans())
	}
}

func TestG2PureBootRefusesInvalidTraceProtocol(t *testing.T) {
	g2PureClearOtherComputeEnvs(t)
	restoreOtelGlobal(t)
	prev := otel.GetTracerProvider()

	t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
	t.Setenv(otelsdk.EndpointEnv, "http://collector:4318")
	t.Setenv(otelsdk.ProtocolEnv, "http/protobuf")

	srv := newServer("https://core:8443", "secret-key", slog.New(slog.DiscardHandler))
	_, err := srv.build()
	if err == nil || !strings.Contains(err.Error(), otelsdk.ProtocolEnv) {
		t.Fatalf("build() = %v, want protocol refusal naming %s", err, otelsdk.ProtocolEnv)
	}
	if otel.GetTracerProvider() != prev {
		t.Fatal("refused g2-pure boot replaced the otel global tracer provider")
	}
}

func TestG2PureBootReusesAuthTelemetryWithoutDuplicateCloser(t *testing.T) {
	g2PureClearOtherComputeEnvs(t)
	restoreOtelGlobal(t)
	t.Setenv(api.AuthComputeEnvVar, "1")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
	t.Setenv(api.VisualizationsComputeEnvVar, "1")

	srv := newServer("https://core:8443", "secret-key", slog.New(slog.DiscardHandler))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })

	if b.libraryAuth == nil || b.libraryAuth.telemetry == nil || b.g2PureTel != b.libraryAuth.telemetry {
		t.Fatalf("expected g2PureTel (%p) to reuse libraryAuth.telemetry (%p)", b.g2PureTel, b.libraryAuth.telemetry)
	}
	otelCount := 0
	for _, c := range b.closers() {
		if c.name == otelProvidersCloser {
			otelCount++
		}
	}
	if otelCount != 1 {
		t.Fatalf("closers = %v, want exactly 1 %s closer", b.closers(), otelProvidersCloser)
	}
}

func TestG2PureBootReusesAllEarlierLaneTelemetrySlots(t *testing.T) {
	t.Parallel()

	for name, attach := range map[string]func(*boot, *telemetry){
		"auth library":     func(b *boot, tel *telemetry) { b.libraryAuth = &libraryAuth{telemetry: tel} },
		"mutation writer":  func(b *boot, tel *telemetry) { b.adminMutation = &adminMutationRuntime{tel: tel} },
		"collector reader": func(b *boot, tel *telemetry) { b.collectorFailureReader = &collectorFailureReaderRuntime{tel: tel} },
		"supply reader":    func(b *boot, tel *telemetry) { b.supplyChainReader = &supplyChainReaderRuntime{tel: tel} },
		"suppression writer": func(b *boot, tel *telemetry) {
			b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{tel: tel}
		},
		"code-flow reader": func(b *boot, tel *telemetry) { b.codeFlowReader = &codeFlowReaderRuntime{tel: tel} },
		"code stores":      func(b *boot, tel *telemetry) { b.codeStores = &codeStoresRuntime{tel: tel} },
		"status reader":    func(b *boot, tel *telemetry) { b.statusReader = &statusReaderRuntime{tel: tel} },
		"impact reader":    func(b *boot, tel *telemetry) { b.impactReader = &impactReaderRuntime{tel: tel} },
		"repositories reader": func(b *boot, tel *telemetry) {
			b.repositoriesReader = &repositoriesReaderRuntime{tel: tel}
		},
		"findings reader": func(b *boot, tel *telemetry) { b.findingsReader = &findingsReaderRuntime{tel: tel} },
		"package registry reader": func(b *boot, tel *telemetry) {
			b.packageRegistryReader = &packageRegistryReaderRuntime{tel: tel}
		},
		"content reader": func(b *boot, tel *telemetry) { b.contentReader = &contentReaderRuntime{tel: tel} },
		"wave telemetry": func(b *boot, tel *telemetry) { b.waveTelemetry = tel },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("buildTelemetry: %v", err)
			}
			t.Cleanup(func() { tel.shutdown(context.Background()) })

			srv := api.NewServer("https://core.invalid:8443", "secret-key")
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			attach(b, tel)

			err = applyG2PureComputeWith(b, srv, g2PureBootEnv(map[string]string{
				api.SurfaceInventoryComputeEnvVar: "1",
			}), "secret-key", slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("applyG2PureComputeWith: %v", err)
			}
			if b.g2PureTel != tel {
				t.Fatalf("g2PureTel = %p, want reused %p", b.g2PureTel, tel)
			}
			for _, c := range b.pools {
				if c.name == otelProvidersCloser {
					t.Fatal("reused telemetry must not record a duplicate otel_providers closer")
				}
			}
		})
	}
}
