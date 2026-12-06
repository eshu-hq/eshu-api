// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

func TestCollectorExtractionReadinessBootFlagOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	if err := applyCollectorExtractionReadinessCompute(api.NewServer("https://core.invalid:8443", "k"), nil, "k", nil); err != nil {
		t.Fatalf("applyCollectorExtractionReadinessCompute(nil getenv): %v", err)
	}

	var readKeys []string
	getenv := func(k string) string {
		readKeys = append(readKeys, k)
		return ""
	}
	var logs bytes.Buffer
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(core.Close)

	srv := api.NewServer(core.URL, "secret-key")
	if err := applyCollectorExtractionReadinessCompute(srv, getenv, "secret-key", slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("applyCollectorExtractionReadinessCompute: %v", err)
	}
	if len(readKeys) != 1 || readKeys[0] != api.CollectorExtractionReadinessComputeEnvVar {
		t.Fatalf("readKeys = %v, want only [%s]", readKeys, api.CollectorExtractionReadinessComputeEnvVar)
	}
	if logs.Len() != 0 {
		t.Fatalf("logs = %s, want silent when flag is off", logs.String())
	}

	for _, p := range []string{"/api/v0/collector-extraction-readiness", "/api/v0/collector-extraction-readiness/git"} {
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, g2PureAuthedReq(http.MethodGet, p, "", "secret-key"))
		if rec.Code != http.StatusTeapot {
			t.Fatalf("flag-off %s status = %d, want 418 from stub core", p, rec.Code)
		}
	}
}

func TestCollectorExtractionReadinessBootRefusesNonProductionQueryProfile(t *testing.T) {
	t.Parallel()

	for _, prof := range []string{"local_lightweight", "staging", "PRODUCTION", "dev"} {
		t.Run("invalid_"+prof, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("https://core.invalid:8443", "secret-key")
			err := applyCollectorExtractionReadinessCompute(srv, g2PureBootEnv(map[string]string{
				api.CollectorExtractionReadinessComputeEnvVar: "1",
				g2PureQueryProfileEnv:                         prof,
			}), "secret-key", nil)
			if err == nil {
				t.Fatalf("expected error for %s=%q", g2PureQueryProfileEnv, prof)
			}
			if !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), prof) {
				t.Fatalf("err = %q, want profile var and invalid value named", err.Error())
			}
		})
	}
	for _, prof := range []string{"", "   ", "production", "  production  "} {
		t.Run("valid_"+prof, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("https://core.invalid:8443", "secret-key")
			err := applyCollectorExtractionReadinessCompute(srv, g2PureBootEnv(map[string]string{
				api.CollectorExtractionReadinessComputeEnvVar: " True ",
				g2PureQueryProfileEnv:                         prof,
			}), "secret-key", nil)
			if err != nil {
				t.Fatalf("unexpected error for %s=%q: %v", g2PureQueryProfileEnv, prof, err)
			}
		})
	}
}

func TestCollectorExtractionReadinessBootEmptyAPIKeyLeavesLibraryNil(t *testing.T) {
	var logs bytes.Buffer
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("core called unexpectedly")
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(core.Close)

	srv := api.NewServer(core.URL, "auth-key")
	err := applyCollectorExtractionReadinessCompute(srv, g2PureBootEnv(map[string]string{
		api.CollectorExtractionReadinessComputeEnvVar: "true",
	}), "", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("applyCollectorExtractionReadinessCompute: %v", err)
	}

	var errCount int
	var hasMissing bool
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err == nil && entry["level"] == "ERROR" {
			errCount++
			if missing, _ := entry["missing"].(string); strings.Contains(missing, "enforcement source (shared key)") {
				hasMissing = true
			}
		}
	}
	if errCount != 1 || !hasMissing {
		t.Fatalf("logs = %s, want 1 ERROR naming enforcement source (shared key)", logs.String())
	}

	for _, p := range []string{"/api/v0/collector-extraction-readiness", "/api/v0/collector-extraction-readiness/git"} {
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, g2PureAuthedReq(http.MethodGet, p, "", "auth-key"))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("nil-library %s status=%d Retry-After=%q, want 503 with empty Retry-After", p, rec.Code, rec.Header().Get("Retry-After"))
		}
	}

	g2PureClearOtherComputeEnvs(t)
	t.Setenv(api.CollectorExtractionReadinessComputeEnvVar, "1")
	var buildLogs bytes.Buffer
	s := newServer(core.URL, "", slog.New(slog.NewJSONHandler(&buildLogs, nil)))
	b, err := s.build()
	if err != nil {
		t.Fatalf("build(): %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	if len(b.closers()) != 0 {
		t.Fatalf("closers = %v, want 0 when apiKey is empty", b.closers())
	}
	if !strings.Contains(buildLogs.String(), "enforcement source (shared key)") {
		t.Fatalf("buildLogs = %s, want missing enforcement source", buildLogs.String())
	}
	rec401 := httptest.NewRecorder()
	b.handler.ServeHTTP(rec401, g2PureAuthedReq(http.MethodGet, "/api/v0/collector-extraction-readiness", "", "any-key"))
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("empty-key build status = %d, want 401", rec401.Code)
	}
}

func TestCollectorExtractionReadinessBootEndToEndHTTP(t *testing.T) {
	g2PureClearOtherComputeEnvs(t)
	restoreOtelGlobal(t)

	var coreHits atomic.Int32
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(core.Close)

	t.Setenv(api.CollectorExtractionReadinessComputeEnvVar, "1")
	s := newServer(core.URL, "secret-key", slog.New(slog.DiscardHandler))
	b, err := s.build()
	if err != nil {
		t.Fatalf("build(): %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	for _, tc := range []struct {
		method, path, accept string
		wantStatus           int
	}{
		{http.MethodGet, "/api/v0/collector-extraction-readiness", "application/json", http.StatusOK},
		{http.MethodGet, "/api/v0/collector-extraction-readiness?limit=3", api.EnvelopeMIME, http.StatusOK},
		{http.MethodHead, "/api/v0/collector-extraction-readiness", "application/json", http.StatusOK},
		{http.MethodGet, "/api/v1/collector-extraction-readiness", "application/json", http.StatusOK},
		{http.MethodGet, "/api/v0/collector-extraction-readiness?limit=0", api.EnvelopeMIME, http.StatusBadRequest},
		{http.MethodGet, "/api/v0/collector-extraction-readiness/git", "application/json", http.StatusOK},
		{http.MethodGet, "/api/v0/collector-extraction-readiness/git", api.EnvelopeMIME, http.StatusOK},
		{http.MethodHead, "/api/v0/collector-extraction-readiness/git", "application/json", http.StatusOK},
		{http.MethodGet, "/api/v0/collector-extraction-readiness/unknown", api.EnvelopeMIME, http.StatusNotFound},
		{http.MethodGet, "/api/v0/collector-extraction-readiness/%20", api.EnvelopeMIME, http.StatusBadRequest},
		{http.MethodGet, "/api/v0/collector-extraction-readiness/git/extra", "application/json", http.StatusNotFound},
	} {
		req := g2PureAuthedReq(tc.method, tc.path, "", "secret-key")
		req.Header.Set("Accept", tc.accept)
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus {
			t.Fatalf("%s %s (%s) status=%d want=%d body=%s", tc.method, tc.path, tc.accept, rec.Code, tc.wantStatus, rec.Body.String())
		}
	}

	// Keyless 401
	rec401 := httptest.NewRecorder()
	b.handler.ServeHTTP(rec401, g2PureAuthedReq(http.MethodGet, "/api/v0/collector-extraction-readiness", "", ""))
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("401 status=%d", rec401.Code)
	}
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits after shared-key + 401 calls = %d, want 0", coreHits.Load())
	}

	// Foreign credentials relay to core.
	reqForeign := g2PureAuthedReq(http.MethodGet, "/api/v0/collector-extraction-readiness/git", "", "scoped-token")
	recForeign := httptest.NewRecorder()
	b.handler.ServeHTTP(recForeign, reqForeign)
	if recForeign.Code != http.StatusTeapot || coreHits.Load() != 1 {
		t.Fatalf("foreign relay status=%d coreHits=%d, want 418 and 1", recForeign.Code, coreHits.Load())
	}

	reqCookie := g2PureAuthedReq(http.MethodGet, "/api/v0/collector-extraction-readiness", "", "")
	reqCookie.Header.Set("Cookie", "eshu_session=sess-1")
	recCookie := httptest.NewRecorder()
	b.handler.ServeHTTP(recCookie, reqCookie)
	if recCookie.Code != http.StatusTeapot || coreHits.Load() != 2 {
		t.Fatalf("cookie relay status=%d coreHits=%d, want 418 and 2", recCookie.Code, coreHits.Load())
	}
}

func TestCollectorExtractionReadinessBootOTELOwnedAndReused(t *testing.T) {
	t.Run("owned OTEL tail, closer, and span export", func(t *testing.T) {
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
		t.Setenv(api.VisualizationsComputeEnvVar, "")
		t.Setenv(api.ServiceReportComputeEnvVar, "")
		t.Setenv(api.CollectorExtractionReadinessComputeEnvVar, "1")

		want, err := os.ReadFile(metricsGolden)
		if err != nil {
			t.Fatalf("read golden: %v", err)
		}
		s := newServer("https://core:8443", "secret-key", slog.New(slog.NewTextHandler(io.Discard, nil)))
		b, err := s.build()
		if err != nil {
			t.Fatalf("build(): %v", err)
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, s.log) })

		closers := b.closers()
		if len(closers) != 1 || closers[0].name != otelProvidersCloser {
			t.Fatalf("closers = %v, want single %s", closers, otelProvidersCloser)
		}
		body := getMetrics(t, b.handler)
		tail, ok := strings.CutPrefix(body, string(want))
		if !ok || !strings.Contains(tail, `target_info{service_name="eshu-api",service_namespace="eshu"} 1`) {
			t.Fatalf("metrics tail missing target_info:\n%s", body)
		}
		tp := b.wave5Telemetry.providers.TracerProvider()
		if otel.GetTracerProvider() != tp {
			t.Fatal("readiness boot did not install its tracer provider as otel global")
		}

		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, g2PureAuthedReq(http.MethodGet, "/api/v0/collector-extraction-readiness/git", "", "secret-key"))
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
			t.Fatalf("exported spans = %+v, want eshu-api.library.local", exp.GetSpans())
		}
	})

	t.Run("reuses g2PureTel and services telemetry without duplicate closer", func(t *testing.T) {
		g2PureClearOtherComputeEnvs(t)
		restoreOtelGlobal(t)
		t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
		t.Setenv(api.CollectorExtractionReadinessComputeEnvVar, "1")

		s := newServer("https://core:8443", "secret-key", slog.New(slog.DiscardHandler))
		b, err := s.build()
		if err != nil {
			t.Fatalf("build(): %v", err)
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, s.log) })

		otelCount := 0
		for _, c := range b.closers() {
			if c.name == otelProvidersCloser {
				otelCount++
			}
		}
		if otelCount != 1 {
			t.Fatalf("closers = %v, want exactly 1 %s closer", b.closers(), otelProvidersCloser)
		}
		if b.wave5Telemetry != b.g2PureTel {
			t.Fatalf("wave5Telemetry (%p) != g2PureTel (%p)", b.wave5Telemetry, b.g2PureTel)
		}

		// Reuses servicesReader telemetry directly without adding a closer.
		tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("buildTelemetry: %v", err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		srv := api.NewServer("https://core.invalid:8443", "secret-key")
		bSvc := &boot{api: srv, servicesReader: &servicesReaderRuntime{tel: tel}}
		if err := applyCollectorExtractionReadinessComputeWith(bSvc, srv, g2PureBootEnv(map[string]string{
			api.CollectorExtractionReadinessComputeEnvVar: "1",
		}), "secret-key", slog.New(slog.DiscardHandler)); err != nil {
			t.Fatalf("applyCollectorExtractionReadinessComputeWith: %v", err)
		}
		if bSvc.wave5Telemetry != tel || len(bSvc.closers()) != 0 {
			t.Fatalf("services reuse wave5Telemetry=%p want=%p closers=%v", bSvc.wave5Telemetry, tel, bSvc.closers())
		}
	})

	t.Run("refuses invalid OTLP trace protocol", func(t *testing.T) {
		g2PureClearOtherComputeEnvs(t)
		restoreOtelGlobal(t)
		t.Setenv(api.CollectorExtractionReadinessComputeEnvVar, "1")
		t.Setenv(otelsdk.EndpointEnv, "http://collector:4318")
		t.Setenv(otelsdk.ProtocolEnv, "http/protobuf")

		s := newServer("https://core:8443", "secret-key", slog.New(slog.DiscardHandler))
		_, err := s.build()
		if err == nil || !strings.Contains(err.Error(), otelsdk.ProtocolEnv) {
			t.Fatalf("build() = %v, want protocol refusal naming %s", err, otelsdk.ProtocolEnv)
		}
	})

	t.Run("mux builder error shuts down owned telemetry and fails boot", func(t *testing.T) {
		g2PureClearOtherComputeEnvs(t)
		restoreOtelGlobal(t)

		orig := collectorExtractionReadinessMuxBuilder
		collectorExtractionReadinessMuxBuilder = func(func(string) string, string, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
			return nil, errors.New("boom readiness mux")
		}
		t.Cleanup(func() { collectorExtractionReadinessMuxBuilder = orig })

		t.Setenv(api.CollectorExtractionReadinessComputeEnvVar, "1")
		s := newServer("https://core:8443", "secret-key", slog.New(slog.DiscardHandler))
		_, err := s.build()
		if err == nil || !strings.Contains(err.Error(), "boom readiness mux") {
			t.Fatalf("build() = %v, want boom readiness mux error", err)
		}
	})
}
