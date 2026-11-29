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

// Auth-G5b lane hazards (G5 ruling sections 7 and 8): several G5b answers
// show a one-time secret exactly once (the invitation create 201 carries
// the invite code, the break-glass enable 201 the break-glass code, the
// setup/mfa 200 the recovery codes, the CSRF token, and the session
// cookie), and the requests carry passwords and codes in their bodies.
// The reused write lane must pass a late 2xx through verbatim, never
// read a request body, and never put a body, query, or secret on the
// request log line or the metrics.

// g5bLateInvite is a late invitation create answer with its one-time code.
const g5bLateInvite = "{\"invite_code\":\"inv-code-canary-1\",  \"invite_id\":\"inv-new\",\"expires_at\":\"2026-12-01T00:00:00Z\"}\n"

// g5bLateSetup is a late setup/mfa completion with its recovery codes and
// CSRF token.
const g5bLateSetup = "{\"status\":\"completed\",\"recovery_codes\":[\"rc-canary-1\",\"rc-canary-2\"],\"csrf_token\":\"csrf-canary-1\"}\n"

// g5bLateLibrary waits for its request context to end, the way a library
// whose transaction committed just as the lane deadline passed would, and
// then answers the route's success status with its one-time secret.
type g5bLateLibrary struct{}

func (g5bLateLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == "/api/v0/auth/setup/mfa" {
		w.Header().Add("Set-Cookie", "__Host-eshu_session=sess-canary-1; Path=/; Secure; HttpOnly")
		w.Header().Add("Set-Cookie", "__Host-eshu_csrf=csrf-canary-1; Path=/; Secure")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(g5bLateSetup))
		return
	}
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(g5bLateInvite))
}

// TestAuthG5bLate2xxPassesWithSecretsIntact pins the reused write lane on
// G5b: a late 201 invitation create with its invite code and a late
// setup/mfa 200 with its recovery codes, CSRF token, and both cookies pass
// through after the budget with status, headers, and bytes verbatim, never
// the lane 503, never Retry-After, and the request line files local_ok
// with failure=late_commit and no secret.
func TestAuthG5bLate2xxPassesWithSecretsIntact(t *testing.T) {
	for _, tc := range []struct {
		path    string
		status  int
		body    string
		cookies int
	}{
		{"/api/v0/auth/local/invitations", http.StatusCreated, g5bLateInvite, 0},
		{"/api/v0/auth/setup/mfa", http.StatusOK, g5bLateSetup, 2},
	} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG5bLibrary(g5bLateLibrary{})
		srv.authG2Budget = g2TestBudget
		rec := g2Serve(srv, http.MethodPost, tc.path, func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		})
		if rec.Code != tc.status || rec.Body.String() != tc.body {
			t.Errorf("POST %s late = %d %q, want the library %d answer verbatim", tc.path, rec.Code, rec.Body.String(), tc.status)
		}
		h := rec.Header()
		if h.Get("Content-Type") != "application/json" || h.Get("Cache-Control") != "no-store" || len(h.Values("Set-Cookie")) != tc.cookies {
			t.Errorf("POST %s late headers = %v, want the library headers verbatim", tc.path, h)
		}
		if h.Get("Retry-After") != "" {
			t.Errorf("POST %s late carries Retry-After %q", tc.path, h.Get("Retry-After"))
		}
		line := g2RequestLine(t, &logs)
		if line["outcome"] != outcomeLocalOK || line["failure"] != reasonLateCommit {
			t.Errorf("POST %s late log outcome=%v failure=%v, want %s %s", tc.path, line["outcome"], line["failure"], outcomeLocalOK, reasonLateCommit)
		}
		for _, canary := range []string{"inv-code-canary", "rc-canary", "csrf-canary", "sess-canary"} {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("POST %s late: the log carries %q: %s", tc.path, canary, logs.String())
			}
		}
	}
}

// g5bCanaries are the secret-shaped strings the request-log test plants
// in bodies, queries, cookies, headers, and library answers.
var g5bCanaries = []string{
	"pw-canary-7f1", "invite-canary-7f1", "bg-canary-7f1", "totp-canary-7f1", "rc-canary-7f1",
	"csrf-canary-7f1", "cookie-canary-7f1", "query-canary-7f1", "setcookie-canary-7f1",
}

// g5bCanaryBody is a request body carrying every credential field a G5b
// route reads.
const g5bCanaryBody = `{"password":"pw-canary-7f1","new_password":"pw-canary-7f1","invite_code":"invite-canary-7f1",` +
	`"break_glass_code":"bg-canary-7f1","totp_code":"totp-canary-7f1","recovery_codes":["rc-canary-7f1"]}`

// bodyCheckingLibrary reads the request body it is handed and records
// whether every byte the client sent arrived (the lane read none of it),
// then answers secrets in its body and a Set-Cookie.
type bodyCheckingLibrary struct {
	intact []bool
}

func (l *bodyCheckingLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	l.intact = append(l.intact, string(raw) == g5bCanaryBody)
	w.Header().Set("Set-Cookie", "__Host-eshu_session=setcookie-canary-7f1; Path=/; Secure; HttpOnly")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(`{"invite_code":"invite-canary-7f1","break_glass_code":"bg-canary-7f1","recovery_codes":["rc-canary-7f1"],"csrf_token":"csrf-canary-7f1"}`))
}

// TestAuthG5bRequestLogNeverCarriesBodyOrSecrets pins the logging hazard
// (G5 ruling section 7): on every G5b spelling, served by the library, by
// the late write lane, and by the unconfigured local 503, the library
// receives the request body byte for byte (the lane never reads it), and
// neither the request log line nor GET /metrics carries any byte of the
// body, the query, the cookie, the CSRF header, or the library's answer.
func TestAuthG5bRequestLogNeverCarriesBodyOrSecrets(t *testing.T) {
	lib := &bodyCheckingLibrary{}
	for _, leg := range []struct {
		name string
		lib  http.Handler
		late bool
	}{{"library", lib, false}, {"late", g5bLateLibrary{}, true}, {"unconfigured", nil, false}} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG5bLibrary(leg.lib)
		if leg.late {
			srv.authG2Budget = g2TestBudget
		}
		h := srv.Handler("")
		lines := 0
		for _, p := range g5bProbes() {
			req := httptest.NewRequest(p.method, p.path+"?code=query-canary-7f1&invite_code=query-canary-7f1", strings.NewReader(g5bCanaryBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Correlation-ID", "corr-g5b-log")
			req.Header.Set("X-Eshu-CSRF", "csrf-canary-7f1")
			req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "cookie-canary-7f1"})
			h.ServeHTTP(httptest.NewRecorder(), req)
			lines++
		}
		metrics := httptest.NewRecorder()
		h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if got := strings.Count(logs.String(), `"msg":"api request"`); got != lines {
			t.Fatalf("%s: %d api request lines, want %d (one per request)", leg.name, got, lines)
		}
		for _, canary := range g5bCanaries {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("%s: the request log carries %q", leg.name, canary)
			}
			if strings.Contains(metrics.Body.String(), canary) {
				t.Errorf("%s: GET /metrics carries %q", leg.name, canary)
			}
		}
	}
	if len(lib.intact) != len(g5bProbes()) {
		t.Fatalf("library saw %d requests, want %d", len(lib.intact), len(g5bProbes()))
	}
	for i, ok := range lib.intact {
		if !ok {
			t.Errorf("request %d: the library did not receive the client body intact; the lane read it", i)
		}
	}
}
