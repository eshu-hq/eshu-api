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

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

func TestServiceReportBootFlagOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	// Nil getenv is treated as flag OFF without error.
	if err := applyServiceReportCompute(api.NewServer("https://core.invalid:8443", "k"), nil, "k", nil); err != nil {
		t.Fatalf("applyServiceReportCompute(nil getenv): %v", err)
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
	if err := applyServiceReportCompute(srv, getenv, "secret-key", slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("applyServiceReportCompute: %v", err)
	}
	if len(readKeys) != 1 || readKeys[0] != api.ServiceReportComputeEnvVar {
		t.Fatalf("readKeys = %v, want only [%s]", readKeys, api.ServiceReportComputeEnvVar)
	}
	if logs.Len() != 0 {
		t.Fatalf("logs = %s, want silent when flag is off", logs.String())
	}

	rec := httptest.NewRecorder()
	srv.Handler("").ServeHTTP(rec, g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", `{"dossier":{"service":"checkout"}}`, "secret-key"))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("flag-off status = %d, want 418 from stub core", rec.Code)
	}
}

func TestServiceReportBootRefusesNonProductionQueryProfile(t *testing.T) {
	t.Parallel()

	for _, prof := range []string{"local_lightweight", "staging", "PRODUCTION", "dev"} {
		t.Run("invalid_"+prof, func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("https://core.invalid:8443", "secret-key")
			err := applyServiceReportCompute(srv, g2PureBootEnv(map[string]string{
				api.ServiceReportComputeEnvVar: "1",
				g2PureQueryProfileEnv:          prof,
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
			err := applyServiceReportCompute(srv, g2PureBootEnv(map[string]string{
				api.ServiceReportComputeEnvVar: " True ",
				g2PureQueryProfileEnv:          prof,
			}), "secret-key", nil)
			if err != nil {
				t.Fatalf("unexpected error for %s=%q: %v", g2PureQueryProfileEnv, prof, err)
			}
		})
	}
}

func TestServiceReportBootEmptyAPIKeyLeavesLibraryNil(t *testing.T) {
	var logs bytes.Buffer
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("core called unexpectedly")
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(core.Close)

	srv := api.NewServer(core.URL, "auth-key")
	err := applyServiceReportCompute(srv, g2PureBootEnv(map[string]string{
		api.ServiceReportComputeEnvVar: "true",
	}), "", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("applyServiceReportCompute: %v", err)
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

	rec := httptest.NewRecorder()
	srv.Handler("").ServeHTTP(rec, g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", `{"dossier":{"service":"checkout"}}`, "auth-key"))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("nil-library status=%d Retry-After=%q, want 503 with empty Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}

	// Full s.build() with empty apiKey opens zero OTEL closers and serves 401 externally.
	g2PureClearOtherComputeEnvs(t)
	t.Setenv(api.ServiceReportComputeEnvVar, "1")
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
	b.handler.ServeHTTP(rec401, g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", `{"dossier":{"service":"checkout"}}`, "any-key"))
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("empty-key build status = %d, want 401", rec401.Code)
	}
}

func TestServiceReportBootEndToEndHTTP(t *testing.T) {
	g2PureClearOtherComputeEnvs(t)
	restoreOtelGlobal(t)

	var coreHits atomic.Int32
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(core.Close)

	t.Setenv(api.ServiceReportComputeEnvVar, "1")
	s := newServer(core.URL, "secret-key", slog.New(slog.DiscardHandler))
	b, err := s.build()
	if err != nil {
		t.Fatalf("build(): %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	// 200 OK (plain + envelope)
	for _, accept := range []string{"application/json", api.EnvelopeMIME} {
		req := g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", `{"dossier":{"service":"checkout"}}`, "secret-key")
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("200 (%s) status=%d body=%s", accept, rec.Code, rec.Body.String())
		}
	}

	// 400 Bad Request (missing dossier, unknown field)
	for _, body := range []string{`{}`, `{"dossire":{"service":"checkout"}}`} {
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", body, "secret-key"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("400 (%s) status=%d body=%s", body, rec.Code, rec.Body.String())
		}
	}

	// 413 Request Entity Too Large (> 1 MiB)
	oversize := `{"dossier":{"service":"checkout","pad":"` + strings.Repeat("x", (1<<20)+64) + `"}}`
	rec413 := httptest.NewRecorder()
	b.handler.ServeHTTP(rec413, g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", oversize, "secret-key"))
	if rec413.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("413 status=%d body=%s", rec413.Code, rec413.Body.String())
	}

	// 401 Unauthorized (keyless)
	rec401 := httptest.NewRecorder()
	b.handler.ServeHTTP(rec401, g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", `{"dossier":{"service":"checkout"}}`, ""))
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("401 status=%d", rec401.Code)
	}
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits after shared-key + 401 calls = %d, want 0", coreHits.Load())
	}

	// Foreign credentials relay to core.
	reqForeign := g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", `{"dossier":{"service":"checkout"}}`, "scoped-token")
	recForeign := httptest.NewRecorder()
	b.handler.ServeHTTP(recForeign, reqForeign)
	if recForeign.Code != http.StatusTeapot || coreHits.Load() != 1 {
		t.Fatalf("foreign relay status=%d coreHits=%d, want 418 and 1", recForeign.Code, coreHits.Load())
	}

	reqCookie := g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", `{"dossier":{"service":"checkout"}}`, "")
	reqCookie.Header.Set("Cookie", "eshu_session=sess-1")
	recCookie := httptest.NewRecorder()
	b.handler.ServeHTTP(recCookie, reqCookie)
	if recCookie.Code != http.StatusTeapot || coreHits.Load() != 2 {
		t.Fatalf("cookie relay status=%d coreHits=%d, want 418 and 2", recCookie.Code, coreHits.Load())
	}
}

func TestServiceReportBootOTELOwnedAndReused(t *testing.T) {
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
		t.Setenv(api.ServiceReportComputeEnvVar, "1")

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
		tp := b.g2PureTel.providers.TracerProvider()
		if otel.GetTracerProvider() != tp {
			t.Fatal("service report boot did not install its tracer provider as otel global")
		}

		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, g2PureAuthedReq(http.MethodPost, "/api/v0/service/report/compose", `{"dossier":{"service":"checkout"}}`, "secret-key"))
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

	t.Run("reuses g2PureTel without duplicate closer when both flags on", func(t *testing.T) {
		g2PureClearOtherComputeEnvs(t)
		restoreOtelGlobal(t)
		t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
		t.Setenv(api.ServiceReportComputeEnvVar, "1")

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
	})

	t.Run("refuses invalid OTLP trace protocol", func(t *testing.T) {
		g2PureClearOtherComputeEnvs(t)
		restoreOtelGlobal(t)
		t.Setenv(api.ServiceReportComputeEnvVar, "1")
		t.Setenv(otelsdk.EndpointEnv, "http://collector:4318")
		t.Setenv(otelsdk.ProtocolEnv, "http/protobuf")

		s := newServer("https://core:8443", "secret-key", slog.New(slog.DiscardHandler))
		_, err := s.build()
		if err == nil || !strings.Contains(err.Error(), otelsdk.ProtocolEnv) {
			t.Fatalf("build() = %v, want protocol refusal naming %s", err, otelsdk.ProtocolEnv)
		}
	})

	t.Run("mounter error shuts down owned telemetry and fails boot", func(t *testing.T) {
		g2PureClearOtherComputeEnvs(t)
		restoreOtelGlobal(t)

		orig := serviceReportComposeMounter
		serviceReportComposeMounter = func(*http.ServeMux) error {
			return errors.New("boom mount")
		}
		t.Cleanup(func() { serviceReportComposeMounter = orig })

		t.Setenv(api.ServiceReportComputeEnvVar, "1")
		s := newServer("https://core:8443", "secret-key", slog.New(slog.DiscardHandler))
		_, err := s.build()
		if err == nil || !strings.Contains(err.Error(), "boom mount") {
			t.Fatalf("build() = %v, want boom mount error", err)
		}
	})
}
