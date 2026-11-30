// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// g6aCanaryQuery is the query-string canary every G6a canary request
// carries: no log line, span, or metric may echo it.
const g6aCanaryQuery = "?code=g6a-canary-query&state=g6a-canary-query"

// g6aSpanText flattens every recorded span (name, status description,
// attributes, events and their attributes) into one string for the
// canary scan.
func g6aSpanText(spans tracetest.SpanStubs) string {
	var b strings.Builder
	for _, s := range spans {
		fmt.Fprintf(&b, "%s|%s|", s.Name, s.Status.Description)
		for _, kv := range s.Attributes {
			fmt.Fprintf(&b, "%s=%s|", kv.Key, kv.Value.String())
		}
		for _, ev := range s.Events {
			fmt.Fprintf(&b, "%s|", ev.Name)
			for _, kv := range ev.Attributes {
				fmt.Fprintf(&b, "%s=%s|", kv.Key, kv.Value.String())
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// TestFixture_AuthG6aRealLibraryTelemetryCarriesNoSecrets is the real-
// library variant of TestAuthG6aRequestLogNeverCarriesBodyQueryOrSecrets
// (G6/G7 ruling section 7): the dest boots the production way, with the
// request log, the boot log, and the library's own logs in one JSON sink
// and the library's spans in an in-memory exporter on the boot's own
// providers. Every G6a route runs against the real admin_write library
// with canaries in the body (the raw external group, which the library
// only ever stores hashed, unknown user and role ids) and in the query,
// success and failure legs both, under the shared key, the admin cookie,
// and no credential. No log line, recorded span, or /metrics line carries
// any canary, the shared key, the cookie, or the CSRF token. Each request
// logs exactly one request line, and the spans and the audit counter
// are non-empty, so a sink that records nothing cannot pass.
func TestFixture_AuthG6aRealLibraryTelemetryCarriesNoSecrets(t *testing.T) {
	core, _ := failingCore(t)
	f := newG6aFixture(t)
	env := g6aFixtureEnv(t, f)
	restoreOtelGlobal(t)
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
	cfg, err := authwrite.LoadConfig(bootEnv(env))
	if err != nil {
		t.Fatalf("authwrite.LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("authwrite.Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	logs := &g5bLockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	srv := api.NewServer(core.URL, g2FixtureKey).WithTelemetry(api.NewTelemetry(log))
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, log)
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g6a == nil {
		t.Fatal("dest boot did not mount the G6a library")
	}
	h := srv.Handler("")
	creds := []g4Case{
		{name: "cookie_admin", apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid), query: g6aCanaryQuery},
		{name: "shared_key", apply: bearer(g2FixtureKey), query: g6aCanaryQuery},
		{name: "no_credential", apply: func(*http.Request) {}, query: g6aCanaryQuery},
	}
	grant := "/api/v0/auth/admin/role-assignments"
	mapping := "/api/v0/auth/admin/idp-group-mappings"
	routes := []g6aRoute{
		{http.MethodPost, "/api/v0/auth/local/invitations/" + g6aInviteRace + "/revoke", `{"note":"g6a-canary-body"}`},
		{http.MethodPost, grant, g6aGrantBody(g6aRaceUser, g6aRaceRole)},
		{http.MethodPost, grant, g6aGrantBody("g6a-canary-user", "g6a-canary-role")},
		{http.MethodPost, grant + "/revoke", g6aGrantBody(g6aRaceUser, g6aRaceRole)},
		{http.MethodPost, mapping, g6aMappingBody("pc-act", "g6a-canary-group", g6aRaceRole)},
		{http.MethodPost, mapping, g6aMappingBody("g6a-canary-provider", "g6a-canary-group-2", "r-reader")},
		{http.MethodDelete, mapping + "/" + g6aMappingRef("pc-act", "t-active", "w-1", g6aRaceRole, g2Hash("g6a-canary-group")), `{"x":"g6a-canary-body"}`},
		{http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", `{"idle_timeout_seconds":1800,"note":"g6a-canary-body"}`},
		{http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", `{"require_sso":"g6a-canary-body"}`},
	}
	requests, successes := 0, 0
	for _, r := range routes {
		for _, c := range creds {
			requests++
			if rec := g4Raw(h, g6aCase(r.method, r.path, r.body, c)); rec.Code >= 200 && rec.Code < 300 {
				successes++
			}
		}
	}
	if successes == 0 {
		t.Fatal("no G6a canary request succeeded; the fixture is not exercising the library")
	}
	if err := lib.telemetry.providers.TracerProvider().ForceFlush(context.Background()); err != nil {
		t.Fatalf("flush spans: %v", err)
	}
	recorded := spans.GetSpans()
	if len(recorded) == 0 {
		t.Fatal("the library recorded no span; the canary scan of spans would be vacuous")
	}
	metrics := getMetrics(t, h)
	if n := auditCounter(t, lib, "ok"); n == 0 {
		t.Fatal("the audit counter did not move; the canary scan of metrics would be vacuous")
	}
	canaries := []string{
		"g6a-canary-query", "g6a-canary-body", "g6a-canary-user", "g6a-canary-role", "g6a-canary-group", "g6a-canary-provider",
		g2FixtureKey, g2CookieValid, "csrf-" + g2CookieValid, f.awRole, g2FixturePassword,
	}
	out := logs.String()
	if got := strings.Count(out, `"msg":"api request"`); got != requests {
		t.Fatalf("%d api request lines, want %d (one per request)", got, requests)
	}
	for sink, text := range map[string]string{"logs": out, "spans": g6aSpanText(recorded), "metrics": metrics} {
		for i, canary := range canaries {
			if strings.Contains(text, canary) {
				// Name the canary by index only: it may be a live secret.
				t.Errorf("the %s carry canary #%d (of %d)", sink, i, len(canaries))
			}
		}
	}
}
