// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Request-header canaries for the real-library log test. The bearer leg is
// built by bearer(), which concatenates the scheme with the named constant,
// so no literal credential header sits in the source.
const (
	g6cHeaderCanary       = "g6c-header-canary"
	g6cBearerHeaderCanary = "esk_g6c_header_bearer_canary"
	g6cCookieHeaderCanary = "g6c-cookie-header-canary"
)

// TestFixture_AuthG6cRequestLogNeverCarriesBodyQueryOrSecrets is the
// real-library variant of TestAuthG6cRequestLogNeverCarriesBodyQueryOrSecrets:
// the dest boots the production way with the request log, the boot log,
// the library's own logs (slog default included), an in-memory span
// exporter, and GET /metrics all captured, and every G6c spelling runs
// against the real provider_read library with canaries in the query, the
// body, and the request headers (a custom header, the Referer, a bearer
// token, and a session cookie), success and denial legs both. No log line,
// span name, attribute, event, or status, and no metric carries any seeded
// ciphertext, nonce, envelope, configuration canary, query or body canary,
// the shared key, or a session cookie. Each request logs exactly one
// request line.
func TestFixture_AuthG6cRequestLogNeverCarriesBodyQueryOrSecrets(t *testing.T) {
	f := newG6cFixture(t)
	core, _ := failingCore(t)
	spans := tracetest.NewInMemoryExporter()
	orig := telemetryBuilder
	telemetryBuilder = func(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
		p, err := otelsdk.New(context.Background(), otelsdk.Config{Getenv: getenv, Logger: log, SpanExporter: spans})
		if err != nil {
			return nil, err
		}
		return telemetryFrom(p, log)
	}
	t.Cleanup(func() { telemetryBuilder = orig })
	logs := &g5bLockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	prevDefault := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(prevDefault) })
	h, lib, _ := g6cDestLog(t, core.URL, g6cFixtureEnv(t, f), log)
	const query = "?tenant_id=g6c-query-canary&provider_config_id=g6c-query-canary"
	const body = `{"sealed_secret":"g6c-body-canary","client_secret":"g6c-body-canary"}`
	requests := 0
	cases := append(g6cCases(),
		g2Case{name: "bearer_header_canary", apply: bearer(g6cBearerHeaderCanary)},
		g2Case{name: "cookie_header_canary", apply: cookie("__Host-eshu_session", g6cCookieHeaderCanary)},
	)
	for _, path := range g6cPaths {
		for _, c := range cases {
			req := httptest.NewRequest(http.MethodGet, path+query, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Correlation-ID", "corr-g6c-real")
			req.Header.Set("X-G6c-Canary", g6cHeaderCanary)
			req.Header.Set("Referer", "https://referer.example/?q="+g6cHeaderCanary)
			c.apply(req)
			h.ServeHTTP(httptest.NewRecorder(), req)
			requests++
		}
	}
	metrics := httptest.NewRecorder()
	h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if err := lib.telemetry.providers.TracerProvider().ForceFlush(context.Background()); err != nil {
		t.Fatalf("flush spans: %v", err)
	}
	recorded := spans.GetSpans()
	if len(recorded) == 0 {
		t.Fatal("no span recorded; the span leg is not exercising the library")
	}
	var spanText strings.Builder
	for _, s := range recorded {
		fmt.Fprintf(&spanText, "%s|%s|%v|", s.Name, s.Status.Description, s.Attributes)
		for _, e := range s.Events {
			fmt.Fprintf(&spanText, "%s|%v|", e.Name, e.Attributes)
		}
	}
	out := logs.String()
	if got := strings.Count(out, `"msg":"api request"`); got != requests {
		t.Fatalf("%d api request lines, want %d (one per request)", got, requests)
	}
	canaries := []string{
		g6cSealedCanary, "nonce-", "ESK1.", g6cConfigCanary, "g6c-query-canary", "g6c-body-canary",
		g6cHeaderCanary, g6cBearerHeaderCanary, g6cCookieHeaderCanary,
		g2FixtureKey, g2CookieValid, g6cCookieOther, g2TokenValid,
	}
	for i, canary := range canaries {
		for what, text := range map[string]string{"logs": out, "spans": spanText.String(), "metrics": metrics.Body.String()} {
			if strings.Contains(text, canary) {
				// Name the canary by index only: it may be a live secret.
				t.Errorf("the %s carry canary #%d (of %d)", what, i, len(canaries))
			}
		}
	}
}
