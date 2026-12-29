// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/eshu-hq/eshu-api/api"
)

// g6dFixtureBearerScheme opens an Authorization header; the canary bearer
// value is appended to it so no full credential literal appears here.
const g6dFixtureBearerScheme = "Bearer "

// g6dIdPCanary is planted in every mock IdP answer: the discovery
// document, the GitHub API root, and the 404 bodies a broken issuer or
// metadata_url gets back (which go-oidc quotes in its error).
const g6dIdPCanary = "g6d-canary-idp-response"

// g6dCanaryBoot boots one dest the production way on env, logging the
// request log, the boot log, and the library's logs into log.
func g6dCanaryBoot(t *testing.T, core string, env map[string]string, log *slog.Logger) http.Handler {
	t.Helper()
	g6dUsePermissiveProbe(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey).WithTelemetry(api.NewTelemetry(log))
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, log)
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g6d == nil {
		t.Fatal("dest boot did not mount the G6d library")
	}
	return srv.Handler("")
}

// TestFixture_AuthG6dRealLibraryLogsCarryNoSecrets is the real-library
// variant of TestAuthG6dRequestLogNeverCarriesBodyQueryOrSecrets (G6/G7
// ruling section 7): the dest boots the production way, with the request
// log, the boot log, and the library's own logs (the slog default
// included) in one JSON sink and a recording tracer as the otel global the
// library's spans use. Both G6d routes run against the real provider_probe
// library and the in-process mock IdP, whose every answer (discovery,
// GitHub API root, and the 404 bodies a broken issuer and a broken SAML
// metadata_url get, which go-oidc quotes in its error) carries a canary,
// with canaries in the body, the query, the bearer, the cookie, and the
// CSRF header too, on success and failure legs both: passing and failing
// probes for every provider kind, enable 200 and 400, the chain's 401, and
// a test-connection 500 whose failure cause lands on a span (a second dest
// whose provider_probe pool is down). No log line, no span, and no GET
// /metrics series carries any canary, nor the decrypted provider secrets
// the probe opened, and each request logs exactly one request line.
func TestFixture_AuthG6dRealLibraryLogsCarryNoSecrets(t *testing.T) {
	core, _ := failingCore(t)
	idp := newG6dIdP(t, g6dIdPCanary)
	f := newG6dFixture(t, testDEK(t), idp)
	env := g6dFixtureEnv(t, f)
	seeder := g2Reference(t, f.owner, env)
	for _, body := range []string{
		g6dOIDCBody(t, "pc-g6d-broken", idp.srv.URL+"/broken", "cid-g6d-broken", "g6d-seed-secret-broken", true),
		g6dJSON(t, map[string]any{
			"provider_config_id": "pc-g6d-saml-broken", "provider_kind": "saml", "entity_id": "https://idp.g6d.invalid/broken",
			"metadata_url": idp.srv.URL + "/broken/metadata", "sp_private_key": idp.keyPEM, "sp_certificate": idp.certPEM,
		}),
	} {
		if rec := g4Raw(seeder, g6bCase("/api/v0/auth/admin/provider-configs", body, g4Case{apply: g6dAdmin})); rec.Code != http.StatusOK {
			t.Fatalf("seed broken config = %d, want 200", rec.Code)
		}
	}
	restoreOtelGlobal(t)
	spans := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	logs := &g5bLockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	prevDefault := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(prevDefault) })
	h := g6dCanaryBoot(t, core.URL, env, log)
	down := maps.Clone(env)
	// The 500 leg's AuthWrite login is the cohesive union (#889) minus
	// the sealed_secret grant: session resolution still works, so the
	// probe reaches the provider store and fails there with 42501,
	// where a dead AuthWrite DSN would fail the chain with 401 first.
	brokenRole := "eshu_api_auth_broken_" + strings.TrimPrefix(f.sessRole, "g2sess_")
	brokenDSN := g6dRole(t, f.g2Fixture, brokenRole,
		authG2SessionGrants+authG3AdminReadGrants+authG4SessionWriteGrants+
			authG5aIdentityLoginGrants+authG5bIdentityWriteGrants+authG6aAdminWriteGrants+
			authG6bProviderWriteGrants+authG6cProviderReadGrants+authG6dProviderProbeGrants)
	mustExec(t, f.owner, "REVOKE SELECT (sealed_secret) ON identity_provider_config_revisions FROM "+brokenRole)
	down[pgpools.AuthWriteDSNEnv] = brokenDSN
	half := g6dCanaryBoot(t, core.URL, down, log)

	const query = "?client_secret=g6d-canary-query&issuer=g6d-canary-query"
	const body = `{"client_secret":"g6d-canary-body","sp_private_key":"g6d-canary-body"}`
	admin := g4Case{apply: g6dAdmin, query: query}
	forged := g4Case{apply: func(r *http.Request) {
		r.Header.Set("Authorization", g6dFixtureBearerScheme+"g6d-canary-bearer")
		r.Header.Set("X-Eshu-CSRF", "g6d-canary-csrf")
		r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g6d-canary-cookie"})
	}, query: query}
	legs := []struct {
		h    http.Handler
		path string
		c    g4Case
	}{
		{h, g6dTestPath(g6dOIDC), admin},
		{h, g6dTestPath("pc-g6d-broken"), admin},
		{h, g6dTestPath(g6dSAMLURL), admin},
		{h, g6dTestPath("pc-g6d-saml-broken"), admin},
		{h, g6dTestPath(g6dGitHub), admin},
		{h, g6dTestPath(g6dDown), admin},
		{h, g6dEnablePath(g6dOIDC), admin},
		{h, g6dEnablePath(g6dNoRedirect), admin},
		{h, g6dEnablePath("pc-g6d-broken"), admin},
		{h, g6dTestPath(g6dOIDC), forged},
		{half, g6dTestPath(g6dOIDC), admin},
	}
	// Each request runs inside the HTTP server span opened by
	// api.Server.Handler (otelHTTPMiddleware), so the library's failure
	// marking (tracing.WriteServerFailure records the exception event
	// and bounded error description on the active request span) lands
	// on the SpanKindServer span where this test reads it.
	statuses := map[int]bool{}
	for _, l := range legs {
		req := g6bCase(l.path, body, l.c).request()
		rec := httptest.NewRecorder()
		l.h.ServeHTTP(rec, req)
		statuses[rec.Code] = true
	}
	for _, code := range []int{http.StatusOK, http.StatusBadRequest, http.StatusUnauthorized, http.StatusInternalServerError} {
		if !statuses[code] {
			t.Errorf("no leg answered %d; the canary does not cover that outcome (got %v)", code, statuses)
		}
	}
	if idp.discovery.Load() == 0 || idp.saml.Load() == 0 || idp.github.Load() == 0 {
		t.Fatal("the mock IdP saw no discovery, metadata or API root request; the canary answers were never read")
	}
	metrics := httptest.NewRecorder()
	h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if metrics.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", metrics.Code)
	}
	out := logs.String()
	if got := strings.Count(out, `"msg":"api request"`); got != len(legs) {
		t.Fatalf("%d api request lines, want %d (one per G6d request; the scrape logs none)", got, len(legs))
	}
	ended := spans.Ended()
	if len(ended) == 0 {
		t.Fatal("the recording tracer saw no span; the library is not tracing through the otel global")
	}
	traced := g6bSpanText(ended)
	marked := 0
	for _, s := range ended {
		if s.SpanKind() == trace.SpanKindServer && s.Status().Code == codes.Error && s.Status().Description != "" && len(s.Events()) > 0 {
			marked++
		}
	}
	if marked == 0 {
		t.Fatal("no request span carries a failure cause; the 500 leg's span marking is not covered")
	}
	canaries := []string{
		g6dIdPCanary, "g6d-canary-query", "g6d-canary-body", "g6d-canary-bearer", "g6d-canary-csrf", "g6d-canary-cookie",
		"g6d-seed-secret-oidc", "g6d-seed-secret-noredirect", "g6d-seed-secret-down", "g6d-seed-secret-gh", "g6d-seed-secret-broken",
		g6dPEMBody(idp.keyPEM), g2FixtureKey, g2CookieValid, "csrf-" + g2CookieValid,
	}
	for i, canary := range canaries {
		for sink, text := range map[string]string{"logs": out, "spans": traced, "metrics": metrics.Body.String()} {
			if strings.Contains(text, canary) {
				// Name the canary by index only: it may be a live secret.
				t.Errorf("the %s carry canary #%d (of %d)", sink, i, len(canaries))
			}
		}
	}
}

// g6dPEMBody is a 40-character run from inside a PEM block's base64 body:
// a fragment of the key that no log may carry.
func g6dPEMBody(block string) string {
	lines := strings.Split(strings.TrimSpace(block), "\n")
	if len(lines) < 3 || len(lines[1]) < 40 {
		return block
	}
	return lines[1][:40]
}
