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
	"sync"
	"testing"
)

// Auth-G5a write lane (G5 ruling sections 7 and 8): every G5a route rides
// the reused write lane (serveAuthLibraryWrite, api/auth_g4_budget.go,
// unchanged). These routes carry credentials both ways: the request body
// holds a password, a recovery code, a TOTP code, or a break-glass code;
// the answer holds a Set-Cookie, a CSRF token, or a TOTP secret shown
// once. A library 2xx committed after the budget must reach the client
// with every one of those bytes intact, and no request or answer byte may
// ever reach the request log line or /metrics.

// g5aSetCookie is the session cookie a late login answer mints.
const g5aSetCookie = "__Host-eshu_session=g5a-minted-session; Path=/; Secure; HttpOnly; SameSite=Lax"

// g5aLateLibrary waits for its request context to end, the way a library
// whose store committed just as the lane deadline passed would, then
// answers the route's own 2xx: a login, rotate, or break-glass 200 with
// Set-Cookie and a CSRF token, a TOTP begin 201 with the one-time secret,
// or a TOTP confirm 204.
type g5aLateLibrary struct{}

func (g5aLateLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	path := strings.TrimSuffix(r.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/totp/begin"):
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(g5aLateTOTPBody))
	case strings.HasSuffix(path, "/totp/confirm"):
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Add("Set-Cookie", g5aSetCookie)
		w.Header().Add("Set-Cookie", "__Host-eshu_csrf=g5a-minted-csrf; Path=/; Secure; SameSite=Strict")
		_, _ = w.Write([]byte(g5aLateSessionBody))
	}
}

const (
	g5aLateSessionBody = "{\"status\":\"authenticated\",  \"csrf_token\":\"g5a-minted-csrf\"}\n"
	g5aLateTOTPBody    = "{\"factor_id\":\"f-late\",\"secret\":\"G5ALATESECRET\",\"otpauth_uri\":\"otpauth://totp/Eshu:a?secret=G5ALATESECRET\"}\n"
)

// TestAuthG5aLate2xxPassesWithSecretsIntact pins the late 2xx rule on all
// five routes: a library 2xx first committed after the budget passes
// through with its status, every Set-Cookie, and the one-time secret body
// verbatim (a late 200 login keeps its cookies and CSRF token, a late 201
// TOTP begin keeps its secret, a late 204 confirm stays a 204), never the
// outcome-unknown 503, and files local_ok with failure=late_commit.
func TestAuthG5aLate2xxPassesWithSecretsIntact(t *testing.T) {
	for _, p := range g5aProbes() {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).
			WithTelemetry(tel).WithAuthG5aLibrary(g5aLateLibrary{})
		srv.authG2Budget = g2TestBudget
		rec := g2Serve(srv, p.method, p.path, func(*http.Request) {})
		path := strings.TrimSuffix(p.path, "/")
		wantStatus, wantBody, wantCookies := http.StatusOK, g5aLateSessionBody, 2
		switch {
		case strings.HasSuffix(path, "/totp/begin"):
			wantStatus, wantBody, wantCookies = http.StatusCreated, g5aLateTOTPBody, 0
		case strings.HasSuffix(path, "/totp/confirm"):
			wantStatus, wantBody, wantCookies = http.StatusNoContent, "", 0
		}
		if rec.Code != wantStatus || rec.Body.String() != wantBody {
			t.Errorf("%s %s late = %d %q, want the library %d %q", p.method, p.path, rec.Code, rec.Body.String(), wantStatus, wantBody)
		}
		cookies := rec.Header().Values("Set-Cookie")
		if len(cookies) != wantCookies || (wantCookies > 0 && cookies[0] != g5aSetCookie) {
			t.Errorf("%s %s late Set-Cookie = %q, want the library's %d cookies verbatim", p.method, p.path, cookies, wantCookies)
		}
		if rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s %s late answer carries Retry-After", p.method, p.path)
		}
		line := logs.String()
		if !strings.Contains(line, `"outcome":"local_ok"`) || !strings.Contains(line, `"failure":"late_commit"`) {
			t.Errorf("%s %s late request log = %s, want outcome local_ok failure late_commit", p.method, p.path, line)
		}
	}
}

// g5aBearerCanary is the bearer token the redaction test sends and then
// scans the log line and /metrics for.
const g5aBearerCanary = "g5aCanaryBearer"

// g5aCanaries are the credential-bearing request fields and answer
// secrets of the five routes. None may ever reach a log line or /metrics.
var g5aCanaries = []string{
	"g5aCanaryLogin", "g5aCanaryPassword", "g5aCanaryCurrent", "g5aCanaryNewPassword",
	"g5aCanaryRecovery", "g5aCanaryTOTPCode", "g5aCanaryBreakGlass", "g5aCanaryFactor",
	"g5aCanaryAccount", "g5aCanaryQuery", "g5aCanaryReqCookie", "g5aCanaryReqCSRF",
	g5aBearerCanary, "g5aCanarySetCookie", "g5aCanaryCSRFCookie", "g5aCanaryRespCSRF",
	"g5aCanarySecret", "g5aCanaryOTPAuth", "g5aCanaryRespRecovery",
}

// g5aCanaryBody is one request body carrying every credential field the
// five routes read.
const g5aCanaryBody = `{"login_id":"g5aCanaryLogin","password":"g5aCanaryPassword",` +
	`"current_password":"g5aCanaryCurrent","new_password":"g5aCanaryNewPassword",` +
	`"recovery_code":"g5aCanaryRecovery","totp_code":"g5aCanaryTOTPCode",` +
	`"break_glass_code":"g5aCanaryBreakGlass","factor_id":"g5aCanaryFactor",` +
	`"code":"g5aCanaryTOTPCode","account_label":"g5aCanaryAccount"}`

// g5aCanaryLibrary reads the request body the way the library does,
// records whether every byte reached it (the lane must never read it
// first), and answers with every secret a G5a answer can carry.
type g5aCanaryLibrary struct {
	mu     sync.Mutex
	bodies []string
}

func (l *g5aCanaryLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	l.mu.Lock()
	l.bodies = append(l.bodies, string(raw))
	l.mu.Unlock()
	w.Header().Add("Set-Cookie", "__Host-eshu_session=g5aCanarySetCookie; Path=/; Secure; HttpOnly")
	w.Header().Add("Set-Cookie", "__Host-eshu_csrf=g5aCanaryCSRFCookie; Path=/; Secure")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(`{"csrf_token":"g5aCanaryRespCSRF","secret":"g5aCanarySecret",` +
		`"otpauth_uri":"otpauth://totp/Eshu:g5aCanaryOTPAuth","recovery_codes":["g5aCanaryRespRecovery"]}`))
}

// TestAuthG5aRequestLogNeverCarriesBodyOrSecrets sends a request carrying
// every credential the five routes accept (body fields, a query value, a
// session cookie, a CSRF header, a bearer) on every G5a spelling, within
// the budget and after it, and requires that the library received the
// whole body unread by the lane, that the client received the library's
// secrets, and that no canary appears on any log line or on GET /metrics.
func TestAuthG5aRequestLogNeverCarriesBodyOrSecrets(t *testing.T) {
	for _, late := range []bool{false, true} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		lib := &g5aCanaryLibrary{}
		var handler http.Handler = lib
		if late {
			handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
				lib.ServeHTTP(w, r)
			})
		}
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).
			WithTelemetry(tel).WithAuthG5aLibrary(handler)
		srv.authG2Budget = g2TestBudget
		h := srv.Handler("")
		for _, p := range g5aProbes() {
			req := httptest.NewRequest(p.method, p.path+"?password=g5aCanaryQuery", strings.NewReader(g5aCanaryBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Eshu-CSRF", "g5aCanaryReqCSRF")
			req.Header.Set("Authorization", "Bearer "+g5aBearerCanary)
			if got := req.Header.Get("Authorization"); !strings.Contains(got, g5aBearerCanary) {
				t.Fatalf("the request carries Authorization %q, want the bearer canary: the no-leak check would be vacuous", got)
			}
			req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g5aCanaryReqCookie"})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), "g5aCanarySecret") ||
				len(rec.Header().Values("Set-Cookie")) != 2 {
				t.Errorf("late=%v %s %s = %d %q, want the library answer with its secrets", late, p.method, p.path, rec.Code, rec.Body.String())
			}
		}
		lib.mu.Lock()
		bodies := append([]string(nil), lib.bodies...)
		lib.mu.Unlock()
		if len(bodies) != len(g5aProbes()) {
			t.Fatalf("late=%v library saw %d requests, want %d", late, len(bodies), len(g5aProbes()))
		}
		for i, b := range bodies {
			if b != g5aCanaryBody {
				t.Errorf("late=%v request %d reached the library with %d body bytes, want all %d: the lane read the body",
					late, i, len(b), len(g5aCanaryBody))
			}
		}
		metrics := httptest.NewRecorder()
		h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if metrics.Code != http.StatusOK || metrics.Body.Len() == 0 {
			t.Fatalf("GET /metrics = %d, want the exposition", metrics.Code)
		}
		if !strings.Contains(logs.String(), `"msg":"api request"`) {
			t.Fatalf("late=%v no request log line was written; the canary check would be vacuous", late)
		}
		for _, canary := range g5aCanaries {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("late=%v a log line carries the credential canary %q", late, canary)
			}
			if strings.Contains(metrics.Body.String(), canary) {
				t.Errorf("late=%v GET /metrics carries the credential canary %q", late, canary)
			}
		}
	}
}
