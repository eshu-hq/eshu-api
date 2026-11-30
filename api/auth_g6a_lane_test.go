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

// Auth-G6a lane hazards (G6/G7 ruling section 7): every G6a route writes
// and appends a governance audit row, so a library 2xx committed after the
// budget must pass through verbatim (a 503 would hide a committed grant,
// revoke, or policy change and invite a blind retry). The requests carry
// a raw IdP group name in the mapping-create body and identifiers in the
// path; the reused write lane never reads a body or query, and neither
// reaches the request log line, a span attribute, or the metrics.

// g6aLateAnswer is a late role-assignment grant answer.
const g6aLateAnswer = "{\"changed\":true,\"role_id\":\"r-late\",\"status\":\"active\",\"user_id\":\"u-late-canary-3c9\"}\n"

// g6aLateLibrary waits for its request context to end, the way a library
// whose transaction committed just as the lane deadline passed would, and
// then answers 200 with its JSON body.
type g6aLateLibrary struct{}

func (g6aLateLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Library-Late", "g6a")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(g6aLateAnswer))
}

// g6aBearerScheme is the Authorization scheme prefix; the header is built
// by concatenation so no literal bearer credential appears in source.
const g6aBearerScheme = "Bearer "

// TestAuthG6aLate2xxPassesIntact pins the reused write lane on every G6a
// spelling: a late 200 passes through after the budget with status,
// headers, and bytes verbatim, never the lane 503, never Retry-After, and
// the request line files local_ok with failure=late_commit and no body
// byte.
func TestAuthG6aLate2xxPassesIntact(t *testing.T) {
	for _, p := range g6aProbes() {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG6aLibrary(g6aLateLibrary{})
		srv.authG2Budget = g2TestBudget
		rec := g2Serve(srv, p.method, p.path, func(r *http.Request) {
			r.Header.Set("Authorization", g6aBearerScheme+skeletonTestKey)
		})
		if rec.Code != http.StatusOK || rec.Body.String() != g6aLateAnswer {
			t.Errorf("%s %s late = %d %q, want the library 200 answer verbatim", p.method, p.path, rec.Code, rec.Body.String())
		}
		h := rec.Header()
		if h.Get("Content-Type") != "application/json" || h.Get("Cache-Control") != "no-store" || h.Get("X-Library-Late") != "g6a" {
			t.Errorf("%s %s late headers = %v, want the library headers verbatim", p.method, p.path, h)
		}
		if h.Get("Retry-After") != "" {
			t.Errorf("%s %s late carries Retry-After %q", p.method, p.path, h.Get("Retry-After"))
		}
		line := g2RequestLine(t, &logs)
		if line["outcome"] != outcomeLocalOK || line["failure"] != reasonLateCommit {
			t.Errorf("%s %s late log outcome=%v failure=%v, want %s %s", p.method, p.path, line["outcome"], line["failure"], outcomeLocalOK, reasonLateCommit)
		}
		if strings.Contains(logs.String(), "u-late-canary-3c9") {
			t.Errorf("%s %s late: the log carries the response body", p.method, p.path)
		}
	}
}

// g6aCanaries are the strings the request-log test plants in bodies,
// queries, cookies, headers, and library answers.
var g6aCanaries = []string{
	"group-canary-3c9", "user-canary-3c9", "role-canary-3c9", "query-canary-3c9", "cookie-canary-3c9",
	"csrf-canary-3c9", "answer-canary-3c9", "setcookie-canary-3c9", "key-canary-3c9",
}

// g6aCanaryBody is a request body carrying every field a G6a route reads.
const g6aCanaryBody = `{"user_id":"user-canary-3c9","role_id":"role-canary-3c9","workspace_id":"w-1",` +
	`"provider_config_id":"pc-1","external_group":"group-canary-3c9","require_sso":true,"idle_timeout_seconds":3600}`

// g6aBodyLibrary reads the request body it is handed and records whether
// every byte the client sent arrived (the lane read none of it), then
// answers canaries in its body and a Set-Cookie.
type g6aBodyLibrary struct {
	intact []bool
}

func (l *g6aBodyLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	l.intact = append(l.intact, string(raw) == g6aCanaryBody)
	w.Header().Set("Set-Cookie", "__Host-eshu_session=setcookie-canary-3c9; Path=/; Secure; HttpOnly")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"mapping_ref":"answer-canary-3c9","user_id":"user-canary-3c9"}`))
}

// TestAuthG6aRequestLogNeverCarriesBodyQueryOrSecrets pins the logging
// hazard (G6/G7 ruling section 7): on every G6a spelling, served by the
// library, by the late write lane, and by the unconfigured local 503, the
// library receives the request body byte for byte (the lane never reads
// it), and neither the request log line nor GET /metrics carries any byte
// of the body, the query, the cookie, the CSRF header, the bearer key, or
// the library's answer.
func TestAuthG6aRequestLogNeverCarriesBodyQueryOrSecrets(t *testing.T) {
	lib := &g6aBodyLibrary{}
	for _, leg := range []struct {
		name string
		lib  http.Handler
		late bool
	}{{"library", lib, false}, {"late", g6aLateLibrary{}, true}, {"unconfigured", nil, false}} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG6aLibrary(leg.lib)
		if leg.late {
			srv.authG2Budget = g2TestBudget
		}
		h := srv.Handler("")
		lines := 0
		for _, p := range g6aProbes() {
			req := httptest.NewRequest(p.method, p.path+"?external_group=query-canary-3c9&user_id=query-canary-3c9", strings.NewReader(g6aCanaryBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Correlation-ID", "corr-g6a-log")
			req.Header.Set("X-Eshu-CSRF", "csrf-canary-3c9")
			req.Header.Set("Authorization", g6aBearerScheme+"key-canary-3c9")
			req.Header.Set("Referer", "https://console.example/admin?q=query-canary-3c9")
			req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "cookie-canary-3c9"})
			h.ServeHTTP(httptest.NewRecorder(), req)
			lines++
		}
		metrics := httptest.NewRecorder()
		h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if got := strings.Count(logs.String(), `"msg":"api request"`); got != lines {
			t.Fatalf("%s: %d api request lines, want %d (one per request)", leg.name, got, lines)
		}
		for _, canary := range g6aCanaries {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("%s: the request log carries %q", leg.name, canary)
			}
			if strings.Contains(metrics.Body.String(), canary) {
				t.Errorf("%s: GET /metrics carries %q", leg.name, canary)
			}
		}
	}
	if len(lib.intact) != len(g6aProbes()) {
		t.Fatalf("library saw %d requests, want %d", len(lib.intact), len(g6aProbes()))
	}
	for i, ok := range lib.intact {
		if !ok {
			t.Errorf("request %d: the library did not receive the client body intact; the lane read it", i)
		}
	}
}
