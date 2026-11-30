// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Auth-G7a lane hazards (G6/G7 ruling sections 5 and 7): the ACS form
// carries the attacker-controlled SAMLResponse and RelayState, the login
// query carries return_to, and the answers carry the session cookies and
// redirect targets. The G7 lane must never read a request body, and never
// put a body, query, Referer, Location, or Set-Cookie byte on the request
// log line or the metrics.

// g7aBearerScheme opens an Authorization header; the canary bearer value
// is concatenated onto it, never spelled as one literal.
const g7aBearerScheme = "Bearer "

// g7aCanaries are the secret-shaped strings the request-log test plants
// in bodies, queries, cookies, headers, and library answers.
var g7aCanaries = []string{
	"samlresponse-canary-7a1", "relaystate-canary-7a1", "returnto-canary-7a1", "query-canary-7a1",
	"referer-canary-7a1", "bearer-canary-7a1", "csrf-canary-7a1", "cookie-canary-7a1",
	"setcookie-canary-7a1", "location-canary-7a1", "answer-canary-7a1",
}

// g7aCanaryForm is an ACS form body carrying the two IdP-posted fields.
const g7aCanaryForm = "SAMLResponse=samlresponse-canary-7a1&RelayState=relaystate-canary-7a1"

// g7aBodyCheckingLibrary reads the request body it is handed and records
// whether every byte the client sent arrived (the lane read none of it),
// then answers a redirect with session cookies and a canary body.
type g7aBodyCheckingLibrary struct {
	intact []bool
}

func (l *g7aBodyCheckingLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	l.intact = append(l.intact, string(raw) == g7aCanaryForm)
	w.Header().Add("Set-Cookie", "__Host-eshu_session=setcookie-canary-7a1; Path=/; Secure; HttpOnly")
	w.Header().Add("Set-Cookie", "__Host-eshu_csrf=setcookie-canary-7a1; Path=/; Secure")
	w.Header().Set("Location", "https://idp.invalid/sso?SAMLRequest=location-canary-7a1")
	w.WriteHeader(http.StatusSeeOther)
	_, _ = w.Write([]byte(`{"csrf_token":"answer-canary-7a1"}`))
}

// TestAuthG7aRequestLogNeverCarriesBodyQueryOrSecrets pins the logging
// hazard (G6/G7 ruling section 7): on every G7a spelling, served by the
// library, by the late G7 lane (a late 303 that passes), and by the
// unconfigured local 503, the library receives the request body byte for
// byte (the lane never reads it), and neither the request log line nor GET
// /metrics carries any byte of the ACS form (SAMLResponse, RelayState),
// the query (return_to), the Referer, the bearer, the cookie, the CSRF
// header, or the library's answer (Set-Cookie, Location, body). The log
// line carries the method and closed labels (api/instrument.go), never the
// path's provider segment or the raw query.
func TestAuthG7aRequestLogNeverCarriesBodyQueryOrSecrets(t *testing.T) {
	lib := &g7aBodyCheckingLibrary{}
	for _, leg := range []struct {
		name string
		lib  http.Handler
		late bool
	}{{"library", lib, false}, {"late", &g7LateLibrary{status: http.StatusSeeOther}, true}, {"unconfigured", nil, false}} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG7aLibrary(leg.lib)
		if leg.late {
			srv.authG2Budget = g2TestBudget
		}
		h := srv.Handler("")
		lines := 0
		for _, p := range g7aProbes() {
			req := httptest.NewRequest(p.method, p.path+"?return_to=/returnto-canary-7a1&probe=query-canary-7a1",
				strings.NewReader(g7aCanaryForm))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("X-Correlation-ID", "corr-g7a-log")
			req.Header.Set("Referer", "https://app.invalid/referer-canary-7a1")
			req.Header.Set("X-Eshu-CSRF", "csrf-canary-7a1")
			req.Header.Set("Authorization", g7aBearerScheme+"bearer-canary-7a1")
			req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "cookie-canary-7a1"})
			h.ServeHTTP(httptest.NewRecorder(), req)
			lines++
		}
		metrics := httptest.NewRecorder()
		h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if got := strings.Count(logs.String(), `"msg":"api request"`); got != lines {
			t.Fatalf("%s: %d api request lines, want %d (one per request)", leg.name, got, lines)
		}
		if strings.Count(logs.String(), `"correlation_id":"corr-g7a-log"`) != lines {
			t.Fatalf("%s: the request lines do not carry the correlation ID; the canary search proves nothing", leg.name)
		}
		if strings.Contains(logs.String(), "pc-g7a") {
			t.Errorf("%s: the request log carries the provider path segment; the line holds closed labels only", leg.name)
		}
		for _, canary := range g7aCanaries {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("%s: the request log carries %q", leg.name, canary)
			}
			if strings.Contains(metrics.Body.String(), canary) {
				t.Errorf("%s: GET /metrics carries %q", leg.name, canary)
			}
		}
	}
	if len(lib.intact) != len(g7aProbes()) {
		t.Fatalf("library saw %d requests, want %d", len(lib.intact), len(g7aProbes()))
	}
	for i, ok := range lib.intact {
		if !ok {
			t.Errorf("request %d: the library did not receive the client body intact; the lane read it", i)
		}
	}
}
