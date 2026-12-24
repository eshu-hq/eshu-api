// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// g7aFixtureBearerScheme opens an Authorization header; the canary bearer
// value is appended to it so no full credential literal appears here.
const g7aFixtureBearerScheme = "Bearer "

// TestFixture_AuthG7aRealLibraryLogsCarryNoSecrets is the real-library
// variant of TestAuthG7aRequestLogNeverCarriesBodyQueryOrSecrets (G6/G7
// ruling section 7): the dest boots the production way, with the request
// log, the boot log, and the library's own logs (including the slog
// default its store-failure lines use) in one JSON sink and a recording
// tracer as the otel global the library's spans use. Every SAML route runs
// against the real saml_login library with canaries in the query (the
// return_to included), the Referer, the bearer, the cookie, and the CSRF
// header, on success and failure legs both: metadata 200 and 404, login
// 302, ACS 303 and 201 (each minting a session), the library's 401 and
// 400, and a 500 whose failure cause lands on a span (the consume step
// refused after a grant is revoked mid-test). The secrets the exchange
// itself carries are canaries too: every SAMLResponse and RelayState the
// browser posts, every AuthnRequest and RelayState in a login Location,
// every Set-Cookie value and CSRF token the ACS mints, and the ACS
// redirect Location. No log line, no span, and no GET /metrics series
// carries any of them, and each request logs exactly one request line.
func TestFixture_AuthG7aRealLibraryLogsCarryNoSecrets(t *testing.T) {
	core, _ := failingCore(t)
	f := newG7aFixture(t)
	idp := newG7aIdP(t)
	logs := &g5bLockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	// The library's store-failure lines log through the slog default;
	// route them into the same sink for the duration of the test.
	prevDefault := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(prevDefault) })
	restoreOtelGlobal(t)
	spans := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	// No exporter is configured, so the boot installs no tracer provider
	// of its own and the recorder stays the global.
	h, _, _ := g7aDestLog(t, core.URL, g7aFixtureEnv(t, f, idp), log)

	const returnTo = "/console/g7a-canary-return"
	query := "?return_to=" + url.QueryEscape(returnTo) + "&probe=g7a-canary-query"
	canaries := []string{
		"g7a-canary-query", "g7a-canary-return", "g7a-canary-referer", "g7a-canary-bearer", "g7a-canary-csrf",
		"g7a-canary-cookie", g2FixtureKey, g2CookieValid,
	}
	creds := func(r *http.Request) {
		r.Header.Set("Referer", "https://g7a-canary-referer.invalid/page?x=1")
		r.Header.Set("Authorization", g7aFixtureBearerScheme+"g7a-canary-bearer")
		r.Header.Set("X-Eshu-CSRF", "g7a-canary-csrf")
		r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g7a-canary-cookie"})
	}
	requests := 0
	statuses := map[int]bool{}
	serve := func(c g7aCase) *httptest.ResponseRecorder {
		if c.apply == nil {
			c.apply = creds
		}
		rec := g7aRaw(h, c)
		requests++
		statuses[rec.Code] = true
		// The answer's own secrets are canaries: minted cookie values, the
		// CSRF token, and every redirect target.
		for _, cookie := range (&http.Response{Header: rec.Header()}).Cookies() {
			if cookie.Value != "" {
				canaries = append(canaries, cookie.Value)
			}
		}
		if m := g7aSecret.FindStringSubmatch(rec.Body.String()); m != nil {
			canaries = append(canaries, strings.TrimSuffix(strings.SplitN(m[0], `":"`, 2)[1], `"`))
		}
		if loc := rec.Header().Get("Location"); loc != "" {
			canaries = append(canaries, loc)
			if u, err := url.Parse(loc); err == nil {
				for _, k := range []string{"SAMLRequest", "RelayState"} {
					if v := u.Query().Get(k); v != "" {
						canaries = append(canaries, v)
					}
				}
			}
		}
		return rec
	}
	acs := func(nameID, startQuery string) {
		rec := serve(g7aCase{method: http.MethodGet, path: g7aBase + "/login", query: startQuery})
		login := parseG7aLogin(t, rec.Header().Get("Location"))
		response := idp.response(t, g7aAssertion{requestID: login.requestID, nameID: nameID})
		canaries = append(canaries, response, login.relayState)
		serve(g7aACS(login, response, creds))
	}
	serve(g7aCase{method: http.MethodGet, path: g7aBase + "/metadata", query: query})
	serve(g7aCase{method: http.MethodGet, path: "/api/v0/auth/saml/providers/pc-g7a-none/metadata", query: query})
	acs(g7aNameAdmin, query)
	acs(g7aNameReader, "?probe=g7a-canary-query")
	acs(g7aNameStranger, query)
	serve(g7aCase{method: http.MethodPost, path: g7aBase + "/acs", query: query, form: "probe=g7a-canary-query"})
	// The dest connects as the cohesive auth role (#889), so the grant
	// whose loss makes the consume step fail is revoked from it, not
	// from the pure saml_login census role.
	mustExec(t, f.owner, fmt.Sprintf("REVOKE SELECT (return_to_path) ON identity_saml_authn_requests FROM %s", f.authRole))
	acs(g7aNameAdmin, query)
	for _, code := range []int{
		http.StatusOK, http.StatusNotFound, http.StatusFound, http.StatusSeeOther, http.StatusCreated,
		http.StatusUnauthorized, http.StatusBadRequest, http.StatusInternalServerError,
	} {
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
	if got := strings.Count(out, `"msg":"api request"`); got != requests {
		t.Fatalf("%d api request lines, want %d (one per SAML request; the scrape logs none)", got, requests)
	}
	ended := spans.Ended()
	if len(ended) == 0 {
		t.Fatal("the recording tracer saw no span; the library is not tracing through the otel global")
	}
	traced := g6bSpanText(ended)
	if !strings.Contains(traced, "permission denied") {
		t.Fatal("no span carries the consume failure cause; the 500 leg is not covered")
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
