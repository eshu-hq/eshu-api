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

// Auth-G6d lane hazards (G6/G7 ruling sections 4 and 7): enable and
// test-connection open the sealed provider secret and call the IdP, and
// their answers carry the IdP's pass/fail detail. Enable is a committed
// status write. The reused write lane must pass a late 2xx through
// verbatim, never read a request body, and never put a body, query,
// secret, or the library's answer on the request log line or the metrics.

// g6dLateWrite is a late enable answer: the status flip the library
// committed just as the lane deadline passed.
const g6dLateWrite = "{\"changed\":true,  \"provider_config_id\":\"pc-late\",\"status\":\"active\"}\n"

// g6dLateLibrary waits for its request context to end, the way a library
// whose probe and transaction finished just as the lane deadline passed
// would, and then answers the route's 200.
type g6dLateLibrary struct{}

func (g6dLateLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(g6dLateWrite))
}

// TestAuthG6dLate2xxPassesIntact pins the reused write lane on G6d: a late
// 200 on both routes passes through after the budget with status, headers,
// and bytes verbatim, never the lane 503, never Retry-After, and the
// request line files local_ok with failure=late_commit. Enable served late
// is the write lane rule (ruling section 7): its status flip committed.
func TestAuthG6dLate2xxPassesIntact(t *testing.T) {
	for _, p := range g6dProbes() {
		if strings.HasSuffix(p.path, "/") {
			continue
		}
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG6dLibrary(g6dLateLibrary{})
		srv.authG2Budget = g2TestBudget
		rec := g2Serve(srv, p.method, p.path, func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		})
		if rec.Code != http.StatusOK || rec.Body.String() != g6dLateWrite {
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

// g6dBearerScheme opens an Authorization header; the canary bearer value
// is concatenated onto it, never spelled as one literal.
const g6dBearerScheme = "Bearer "

// g6dCanaries are the secret-shaped strings the request-log test plants
// in bodies, queries, cookies, headers, and library answers (an IdP
// response quoted in the probe detail among them).
var g6dCanaries = []string{
	"client-secret-canary-6d1", "sp-private-key-canary-6d1", "bearer-canary-6d1", "csrf-canary-6d1",
	"cookie-canary-6d1", "query-canary-6d1", "setcookie-canary-6d1", "idp-response-canary-6d1",
}

// g6dCanaryBody is a request body carrying secret-shaped fields. Neither
// G6d route reads a body, but a client may still send one.
const g6dCanaryBody = `{"client_secret":"client-secret-canary-6d1","sp_private_key":"sp-private-key-canary-6d1"}`

// g6dBodyCheckingLibrary reads the request body it is handed and records
// whether every byte the client sent arrived (the lane read none of it),
// then answers a probe detail quoting an IdP response and a Set-Cookie.
type g6dBodyCheckingLibrary struct {
	intact []bool
}

func (l *g6dBodyCheckingLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	l.intact = append(l.intact, string(raw) == g6dCanaryBody)
	w.Header().Set("Set-Cookie", "__Host-eshu_session=setcookie-canary-6d1; Path=/; Secure; HttpOnly")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"provider_config_id":"pc-g6d","ok":false,"detail":"idp-response-canary-6d1"}`))
}

// TestAuthG6dRequestLogNeverCarriesBodyQueryOrSecrets pins the logging
// hazard (G6/G7 ruling section 7): on every G6d spelling, served by the
// library, by the late write lane, and by the unconfigured local 503, the
// library receives the request body byte for byte (the lane never reads
// it), and neither the request log line nor GET /metrics carries any byte
// of the body, the query, the bearer, the cookie, the CSRF header, or the
// library's answer (the IdP detail).
func TestAuthG6dRequestLogNeverCarriesBodyQueryOrSecrets(t *testing.T) {
	lib := &g6dBodyCheckingLibrary{}
	for _, leg := range []struct {
		name string
		lib  http.Handler
		late bool
	}{{"library", lib, false}, {"late", g6dLateLibrary{}, true}, {"unconfigured", nil, false}} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG6dLibrary(leg.lib)
		if leg.late {
			srv.authG2Budget = g2TestBudget
		}
		h := srv.Handler("")
		lines := 0
		for _, p := range g6dProbes() {
			req := httptest.NewRequest(p.method, p.path+"?client_secret=query-canary-6d1&issuer=query-canary-6d1",
				strings.NewReader(g6dCanaryBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Correlation-ID", "corr-g6d-log")
			req.Header.Set("X-Eshu-CSRF", "csrf-canary-6d1")
			req.Header.Set("Authorization", g6dBearerScheme+"bearer-canary-6d1")
			req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "cookie-canary-6d1"})
			h.ServeHTTP(httptest.NewRecorder(), req)
			lines++
		}
		metrics := httptest.NewRecorder()
		h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if got := strings.Count(logs.String(), `"msg":"api request"`); got != lines {
			t.Fatalf("%s: %d api request lines, want %d (one per request)", leg.name, got, lines)
		}
		for _, canary := range g6dCanaries {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("%s: the request log carries %q", leg.name, canary)
			}
			if strings.Contains(metrics.Body.String(), canary) {
				t.Errorf("%s: GET /metrics carries %q", leg.name, canary)
			}
		}
	}
	if len(lib.intact) != len(g6dProbes()) {
		t.Fatalf("library saw %d requests, want %d", len(lib.intact), len(g6dProbes()))
	}
	for i, ok := range lib.intact {
		if !ok {
			t.Errorf("request %d: the library did not receive the client body intact; the lane read it", i)
		}
	}
}
