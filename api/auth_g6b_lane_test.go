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

// Auth-G6b lane hazards (G6/G7 ruling sections 5 and 7): the create and
// update requests carry IdP client secrets and SAML SP private keys in
// their bodies, and every G6b answer is a committed write (a new revision,
// a status flip). The reused write lane must pass a late 2xx through
// verbatim, never read a request body, and never put a body, query, or
// secret on the request log line or the metrics.

// g6bLateWrite is a late create answer: the provider config the library
// committed just as the lane deadline passed.
const g6bLateWrite = "{\"changed\":true,  \"provider_config_id\":\"pc-late\",\"revision_id\":\"rev-late\",\"status\":\"draft\"}\n"

// g6bLateLibrary waits for its request context to end, the way a library
// whose transaction committed just as the lane deadline passed would, and
// then answers the route's 200 with the write result.
type g6bLateLibrary struct{}

func (g6bLateLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(g6bLateWrite))
}

// TestAuthG6bLate2xxPassesIntact pins the reused write lane on G6b: a late
// 200 on each of the four routes passes through after the budget with
// status, headers, and bytes verbatim, never the lane 503, never
// Retry-After, and the request line files local_ok with
// failure=late_commit.
func TestAuthG6bLate2xxPassesIntact(t *testing.T) {
	for _, p := range g6bProbes() {
		if strings.HasSuffix(p.path, "/") {
			continue
		}
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG6bLibrary(g6bLateLibrary{})
		srv.authG2Budget = g2TestBudget
		rec := g2Serve(srv, p.method, p.path, func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		})
		if rec.Code != http.StatusOK || rec.Body.String() != g6bLateWrite {
			t.Errorf("%s %s late = %d %q, want the library 200 answer verbatim", p.method, p.path, rec.Code, rec.Body.String())
		}
		h := rec.Header()
		if h.Get("Content-Type") != "application/json" || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s late headers = %v, want the library headers verbatim", p.method, p.path, h)
		}
		if h.Get("Retry-After") != "" {
			t.Errorf("%s %s late carries Retry-After %q", p.method, p.path, h.Get("Retry-After"))
		}
		line := g2RequestLine(t, &logs)
		if line["outcome"] != outcomeLocalOK || line["failure"] != reasonLateCommit {
			t.Errorf("%s %s late log outcome=%v failure=%v, want %s %s", p.method, p.path, line["outcome"], line["failure"], outcomeLocalOK, reasonLateCommit)
		}
	}
}

// g6bBearerScheme opens an Authorization header; the canary bearer value
// is concatenated onto it, never spelled as one literal.
const g6bBearerScheme = "Bearer "

// g6bCanaries are the secret-shaped strings the request-log test plants
// in bodies, queries, cookies, headers, and library answers.
var g6bCanaries = []string{
	"client-secret-canary-6b1", "sp-private-key-canary-6b1", "sp-cert-canary-6b1", "bearer-canary-6b1",
	"csrf-canary-6b1", "cookie-canary-6b1", "query-canary-6b1", "setcookie-canary-6b1", "answer-canary-6b1",
}

// g6bCanaryBody is a request body carrying every secret field a G6b route
// reads: the OIDC and GitHub client_secret and the SAML SP private key
// and certificate.
const g6bCanaryBody = `{"provider_kind":"oidc","issuer":"https://idp.example","client_id":"cid",` +
	`"client_secret":"client-secret-canary-6b1","sp_private_key":"sp-private-key-canary-6b1",` +
	`"sp_certificate":"sp-cert-canary-6b1","revision_id":"rev-1"}`

// g6bBodyCheckingLibrary reads the request body it is handed and records
// whether every byte the client sent arrived (the lane read none of it),
// then answers a canary in its body and a Set-Cookie.
type g6bBodyCheckingLibrary struct {
	intact []bool
}

func (l *g6bBodyCheckingLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	l.intact = append(l.intact, string(raw) == g6bCanaryBody)
	w.Header().Set("Set-Cookie", "__Host-eshu_session=setcookie-canary-6b1; Path=/; Secure; HttpOnly")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"provider_config_id":"answer-canary-6b1","status":"draft"}`))
}

// TestAuthG6bRequestLogNeverCarriesBodyQueryOrSecrets pins the logging
// hazard (G6/G7 ruling section 7): on every G6b spelling, served by the
// library, by the late write lane, and by the unconfigured local 503, the
// library receives the request body byte for byte (the lane never reads
// it), and neither the request log line nor GET /metrics carries any byte
// of the body (client_secret, sp_private_key, sp_certificate), the query,
// the bearer, the cookie, the CSRF header, or the library's answer.
func TestAuthG6bRequestLogNeverCarriesBodyQueryOrSecrets(t *testing.T) {
	lib := &g6bBodyCheckingLibrary{}
	for _, leg := range []struct {
		name string
		lib  http.Handler
		late bool
	}{{"library", lib, false}, {"late", g6bLateLibrary{}, true}, {"unconfigured", nil, false}} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG6bLibrary(leg.lib)
		if leg.late {
			srv.authG2Budget = g2TestBudget
		}
		h := srv.Handler("")
		lines := 0
		for _, p := range g6bProbes() {
			req := httptest.NewRequest(p.method, p.path+"?client_secret=query-canary-6b1&sp_private_key=query-canary-6b1",
				strings.NewReader(g6bCanaryBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Correlation-ID", "corr-g6b-log")
			req.Header.Set("X-Eshu-CSRF", "csrf-canary-6b1")
			req.Header.Set("Authorization", g6bBearerScheme+"bearer-canary-6b1")
			req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "cookie-canary-6b1"})
			h.ServeHTTP(httptest.NewRecorder(), req)
			lines++
		}
		metrics := httptest.NewRecorder()
		h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if got := strings.Count(logs.String(), `"msg":"api request"`); got != lines {
			t.Fatalf("%s: %d api request lines, want %d (one per request)", leg.name, got, lines)
		}
		for _, canary := range g6bCanaries {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("%s: the request log carries %q", leg.name, canary)
			}
			if strings.Contains(metrics.Body.String(), canary) {
				t.Errorf("%s: GET /metrics carries %q", leg.name, canary)
			}
		}
	}
	if len(lib.intact) != len(g6bProbes()) {
		t.Fatalf("library saw %d requests, want %d", len(lib.intact), len(g6bProbes()))
	}
	for i, ok := range lib.intact {
		if !ok {
			t.Errorf("request %d: the library did not receive the client body intact; the lane read it", i)
		}
	}
}
