// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// g6bFixtureBearerScheme opens an Authorization header; the canary bearer
// value is appended to it so no full credential literal appears here.
const g6bFixtureBearerScheme = "Bearer "

// g6bSpanText flattens every ended span (name, attributes, event names and
// attributes, status description) into one searchable string.
func g6bSpanText(spans []sdktrace.ReadOnlySpan) string {
	var b strings.Builder
	for _, s := range spans {
		fmt.Fprintf(&b, "%s %v %s\n", s.Name(), s.Attributes(), s.Status().Description)
		for _, e := range s.Events() {
			fmt.Fprintf(&b, "  %s %v\n", e.Name, e.Attributes)
		}
	}
	return b.String()
}

// TestFixture_AuthG6bRealLibraryLogsCarryNoSecrets is the real-library
// variant of TestAuthG6bRequestLogNeverCarriesBodyQueryOrSecrets (G6/G7
// ruling section 7): the dest boots the production way, with the request
// log, the boot log, and the library's own logs (including the slog
// default its store-failure line uses) in one JSON sink and a
// recording tracer as the otel global the library's spans use, and every
// G6b route runs against the real provider_write library with secret
// canaries in the body (client_secret, sp_private_key, sp_certificate),
// the query, the bearer, the cookie, and the CSRF header, on success and
// failure legs both (the library's own 400 and 409, the chain's 401, and
// a store-failure 500 whose cause lands on a span). Since coreserve
// v0.9.22 the existing-id create answers 409 (core #12774), so the 500
// leg is forced: an owner-installed trigger raises on one fixed
// provider_config_id, the INSERT fails, and the library logs its own
// store-failure line. No log line, no
// span, and no GET /metrics series carries any canary, and each request
// logs exactly one request line.
func TestFixture_AuthG6bRealLibraryLogsCarryNoSecrets(t *testing.T) {
	f := newG6bFixture(t, testDEK(t))
	env := g6bFixtureEnv(t, f)
	canary := recordCanarySpans(t)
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
	// The library's store-failure line logs through the slog default;
	// route it into the same sink for the duration of the test.
	prevDefault := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(prevDefault) })
	srv := api.NewServer(g2FixtureKey).WithTelemetry(api.NewTelemetry(log))
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, log)
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g6b == nil {
		t.Fatal("dest boot did not mount the G6b library")
	}
	h := srv.Handler("")
	forceG6bStoreFailure(t, f.owner, g6bLogFailID)
	const query = "?client_secret=g6b-canary-query&sp_private_key=g6b-canary-query"
	admin := g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid), query: query}
	shared := g4Case{apply: bearer(g2FixtureKey), query: query}
	forged := g4Case{apply: func(r *http.Request) {
		r.Header.Set("Authorization", g6bFixtureBearerScheme+"g6b-canary-bearer")
		r.Header.Set("X-Eshu-CSRF", "g6b-canary-csrf")
		r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g6b-canary-cookie"})
	}, query: query}
	canaries := []string{
		"g6b-canary-query", "g6b-canary-secret-create", "g6b-canary-secret-update", "g6b-canary-secret-shared",
		"g6b-canary-secret-500", "g6b-canary-secret-pk", "g6b-canary-sp-key", "g6b-canary-sp-cert", "g6b-canary-bearer", "g6b-canary-csrf",
		"g6b-canary-cookie", "g6b-canary-secret-forged", g2FixtureKey, g2CookieValid, "csrf-" + g2CookieValid,
	}
	const base = "/api/v0/auth/admin/provider-configs"
	saml := `{"provider_config_id":"pc-g6b-log-saml","provider_kind":"saml","entity_id":"https://idp.g6b.invalid/saml",` +
		`"metadata_url":"https://idp.g6b.invalid/saml/metadata","sp_private_key":"g6b-canary-sp-key","sp_certificate":"g6b-canary-sp-cert"}`
	legs := []struct {
		path, body string
		c          g4Case
	}{
		{base, g6bOIDCBody("pc-g6b-log", "cid-g6b-log", "g6b-canary-secret-create"), admin},
		{base, saml, admin},
		{base, g6bOIDCBody("", "cid-g6b-log-shared", "g6b-canary-secret-shared"), shared},
		{base + "/" + g6bSeed, g6bOIDCBody("", "cid-g6b-log-upd", "g6b-canary-secret-update"), admin},
		{base + "/" + g6bSeed + "/revert", g6bRevertBody(g6bSeedRev0), admin},
		{base + "/" + g6bSeed + "/disable", `{}`, admin},
		{base, g6bOIDCBody("pc-act", "cid-g6b-log-pk", "g6b-canary-secret-pk"), admin},
		{base, g6bOIDCBody(g6bLogFailID, "cid-g6b-log-500", "g6b-canary-secret-500"), admin},
		{base, `{"provider_kind":"oidc","issuer":"` + g6bIssuer + `","client_id":"cid-none"}`, admin},
		{base, g6bOIDCBody("", "cid-g6b-log-forged", "g6b-canary-secret-forged"), forged},
	}
	statuses := map[int]bool{}
	for _, l := range legs {
		statuses[g4Raw(h, g6bCase(l.path, l.body, l.c)).Code] = true
	}
	for _, code := range []int{http.StatusOK, http.StatusBadRequest, http.StatusUnauthorized, http.StatusConflict, http.StatusInternalServerError} {
		if !statuses[code] {
			t.Errorf("no leg answered %d; the canary does not cover that outcome (got %v)", code, statuses)
		}
	}
	metrics := httptest.NewRecorder()
	h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if metrics.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", metrics.Code)
	}
	out := logs.String()
	if got := strings.Count(out, `"msg":"api request"`); got != len(legs) {
		t.Fatalf("%d api request lines, want %d (one per G6b request; the scrape logs none)", got, len(legs))
	}
	if !strings.Contains(out, "admin provider config write failed") {
		t.Fatal("the library's own store-failure line did not reach the sink; the 500 leg is not covered")
	}
	ended := canary.ended(t, lib.telemetry).Snapshots()
	if len(ended) == 0 {
		t.Fatal("the recording tracer saw no span; the library is not tracing through the otel global")
	}
	traced := g6bSpanText(ended)
	for i, canary := range canaries {
		for sink, text := range map[string]string{"logs": out, "spans": traced, "metrics": metrics.Body.String()} {
			if strings.Contains(text, canary) {
				// Name the canary by index only: it may be a live secret.
				t.Errorf("the %s carry canary #%d (of %d)", sink, i, len(canaries))
			}
		}
	}
}
