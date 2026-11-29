// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Auth-G2 request budget (eshu-hq/eshu-api#524): the flag-ON G2 lane
// bounds each library call with one deadline. A library answer committed
// in time passes through untouched; a first commit after the budget
// expired becomes the lane's retryable 503.

// g2TestBudget is the short budget the unit tests run with.
const g2TestBudget = 40 * time.Millisecond

// stallingLibrary waits for its request context to end, the way a library
// store call blocks on a stalled pool, and then answers what the library's
// cookie path answers on a context error: a bare 401 with its own
// headers. headersFirst sets the library headers before the stall.
type stallingLibrary struct {
	headersFirst bool
}

func (l *stallingLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if l.headersFirst {
		w.Header().Set("Set-Cookie", "__Host-eshu_session=; Max-Age=0")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del(correlationHeader)
	}
	<-r.Context().Done()
	w.Header().Set("Www-Authenticate", "Bearer")
	w.Header().Set("Content-Type", "application/x-library")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(g2LibraryBody))
}

// g2BudgetServer is a flag-ON server with library lib, the short test
// budget, and a JSON logger into logs.
func g2BudgetServer(t *testing.T, lib http.Handler, logs *bytes.Buffer) *Server {
	t.Helper()
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(logs, nil)))
	srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).WithAuthG2Library(lib)
	srv.authG2Budget = g2TestBudget
	return srv
}

// g2RequestLine returns the last "api request" log line in logs.
func g2RequestLine(t *testing.T, logs *bytes.Buffer) map[string]any {
	t.Helper()
	var line map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil && m["msg"] == "api request" {
			line = m
		}
	}
	if line == nil {
		t.Fatalf("no api request line in %s", logs.String())
	}
	return line
}

// TestAuthG2BudgetExpiryAnswersLaneRetryable503 pins the expiry answer:
// every G2 spelling whose library first commits after the budget answers
// 503 backend_unavailable with Retry-After and the fixed message, never
// the library's false 401, and files local_retryable_503 with
// failure=timeout on the request log line.
func TestAuthG2BudgetExpiryAnswersLaneRetryable503(t *testing.T) {
	for _, p := range g2Probes() {
		var logs bytes.Buffer
		srv := g2BudgetServer(t, &stallingLibrary{}, &logs)
		start := time.Now()
		rec := g2Serve(srv, p.method, p.path, func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "valid"})
		})
		if elapsed := time.Since(start); elapsed > g2TestBudget+2*time.Second {
			t.Errorf("%s %s took %s, want about the %s budget", p.method, p.path, elapsed, g2TestBudget)
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s = %d %q, want the lane 503", p.method, p.path, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Retry-After"); got != authG2BudgetRetryAfter {
			t.Errorf("%s %s Retry-After = %q, want %q", p.method, p.path, got, authG2BudgetRetryAfter)
		}
		var body errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s %s body %q is not the lane error shape: %v", p.method, p.path, rec.Body.String(), err)
		}
		if body.ErrorCode != backendUnavailableCode || body.Message != authG2BudgetMessage ||
			body.CorrelationID != "corr-g2" || body.Details["reason"] != reasonTimeout {
			t.Errorf("%s %s body = %+v, want backend_unavailable %q reason timeout", p.method, p.path, body, authG2BudgetMessage)
		}
		line := g2RequestLine(t, &logs)
		if line["outcome"] != outcomeLocalRetryable || line["retry_after"] != true || line["failure"] != reasonTimeout {
			t.Errorf("%s %s log outcome=%v retry_after=%v failure=%v, want %s true %s",
				p.method, p.path, line["outcome"], line["retry_after"], line["failure"], outcomeLocalRetryable, reasonTimeout)
		}
		if line["status"] != float64(http.StatusServiceUnavailable) || line["family"] != p.family {
			t.Errorf("%s %s log status=%v family=%v, want 503 %s", p.method, p.path, line["status"], line["family"], p.family)
		}
	}

	// A library that returns without writing after expiry still gets the
	// lane 503, not an implicit empty 200.
	var logs bytes.Buffer
	silent := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	rec := g2Serve(g2BudgetServer(t, silent, &logs), http.MethodGet, "/api/v0/auth/profile", func(*http.Request) {})
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != authG2BudgetRetryAfter {
		t.Fatalf("silent library after expiry = %d %q, want the lane 503", rec.Code, rec.Body.String())
	}
	if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalRetryable || line["failure"] != reasonTimeout {
		t.Fatalf("silent library log outcome=%v failure=%v, want %s %s", line["outcome"], line["failure"], outcomeLocalRetryable, reasonTimeout)
	}
}

// TestAuthG2BudgetNeverTouchesAnAnswerCommittedInTime pins pass-through:
// a library that commits its status before the budget keeps its status,
// headers, and every byte, including bytes it writes after expiry. A
// library that answers fast files local_ok with no failure.
func TestAuthG2BudgetNeverTouchesAnAnswerCommittedInTime(t *testing.T) {
	late := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-library")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("early;"))
		<-r.Context().Done()
		_, _ = w.Write([]byte("late"))
	})
	var logs bytes.Buffer
	srv := g2BudgetServer(t, late, &logs)
	rec := g2Serve(srv, http.MethodGet, "/api/v0/auth/profile", func(*http.Request) {})
	if rec.Code != http.StatusAccepted || rec.Body.String() != "early;late" || rec.Header().Get("Content-Type") != "application/x-library" {
		t.Fatalf("committed-in-time answer = %d %q %v, want the library 202 bytes untouched", rec.Code, rec.Body.String(), rec.Header())
	}
	if rec.Header().Get("Retry-After") != "" {
		t.Fatalf("committed-in-time answer carries Retry-After %q", rec.Header().Get("Retry-After"))
	}
	if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalOK || line["failure"] != "" {
		t.Fatalf("log outcome=%v failure=%v, want local_ok and no failure", line["outcome"], line["failure"])
	}

	logs.Reset()
	srv = g2BudgetServer(t, &recordingLibrary{}, &logs)
	rec = g2Serve(srv, http.MethodGet, "/api/v0/auth/sessions", func(*http.Request) {})
	if rec.Code != http.StatusAccepted || rec.Body.String() != g2LibraryBody || strings.Join(rec.Header().Values("X-Library"), ",") != "one,two" {
		t.Fatalf("fast answer = %d %q %v, want the library bytes verbatim", rec.Code, rec.Body.String(), rec.Header())
	}
	if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalOK || line["failure"] != "" {
		t.Fatalf("fast log outcome=%v failure=%v, want local_ok and no failure", line["outcome"], line["failure"])
	}
}

// TestAuthG2BudgetDropsLibraryHeadersOnExpiry pins the header restore: the
// headers the library set (or deleted) before the budget expired never
// reach the client; the 503 carries the lane-entry headers (the
// correlation ID) plus its own.
func TestAuthG2BudgetDropsLibraryHeadersOnExpiry(t *testing.T) {
	var logs bytes.Buffer
	srv := g2BudgetServer(t, &stallingLibrary{headersFirst: true}, &logs)
	rec := g2Serve(srv, http.MethodGet, "/api/v0/auth/browser-session", func(*http.Request) {})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane 503", rec.Code, rec.Body.String())
	}
	for _, k := range []string{"Set-Cookie", "Cache-Control", "Www-Authenticate"} {
		if v := rec.Header().Values(k); len(v) != 0 {
			t.Errorf("expiry answer carries library header %s=%v", k, v)
		}
	}
	if got := rec.Header().Get(correlationHeader); got != "corr-g2" {
		t.Errorf("expiry %s = %q, want the lane-entry value corr-g2", correlationHeader, got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("expiry Content-Type = %q, want the lane JSON type", got)
	}
}

// TestAuthG2ClientCancelIsNotBudgetExpiry pins that a canceled caller is
// not a budget expiry: the library's answer passes through and the lane
// files no budget failure. The positive control is the budget expiry
// itself (TestAuthG2BudgetExpiryAnswersLaneRetryable503).
func TestAuthG2ClientCancelIsNotBudgetExpiry(t *testing.T) {
	var logs bytes.Buffer
	srv := g2BudgetServer(t, &stallingLibrary{}, &logs)
	srv.authG2Budget = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/profile", nil).WithContext(ctx)
	req.Header.Set("X-Correlation-ID", "corr-g2")
	rec := httptest.NewRecorder()
	time.AfterFunc(g2TestBudget, cancel)
	srv.Handler("").ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Body.String() != g2LibraryBody {
		t.Fatalf("client cancel = %d %q, want the library answer untouched", rec.Code, rec.Body.String())
	}
	if line := g2RequestLine(t, &logs); line["failure"] != "" || line["outcome"] != outcomeLocalOK {
		t.Fatalf("client cancel log outcome=%v failure=%v, want local_ok and no failure", line["outcome"], line["failure"])
	}
}

// TestAuthG2FlagOffHasNoDeadline pins that the budget lives only on the
// flag-ON library lane: flag off, the legacy d8 handler gets a request
// with no deadline. Flag on, the library sees one.
func TestAuthG2FlagOffHasNoDeadline(t *testing.T) {
	srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey)
	var legacyDeadline bool
	legacy := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, legacyDeadline = r.Context().Deadline()
	})
	srv.serveAuthG2Routed(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v0/auth/profile", nil), legacy)
	if legacyDeadline {
		t.Fatal("flag off: the legacy lane got a request deadline, want none")
	}

	lib := &recordingDeadlineLibrary{}
	srv.WithAuthCompute(true).WithAuthG2Library(lib)
	srv.serveAuthG2Routed(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v0/auth/profile", nil), legacy)
	if !lib.saw {
		t.Fatal("flag on: the library got no request deadline; the budget is not applied")
	}
	if lib.left <= 0 || lib.left > AuthG2RequestBudget {
		t.Fatalf("flag on: library deadline in %s, want within the %s default budget", lib.left, AuthG2RequestBudget)
	}
	// The deadline is stamped microseconds before the library reads it, so
	// it must sit near the full budget. This is the lower bound: a budget
	// shrunk toward zero would still pass every upper-bound check above.
	if lib.left < AuthG2RequestBudget-time.Second {
		t.Fatalf("flag on: library deadline in %s, want at least %s of the %s default budget", lib.left, AuthG2RequestBudget-time.Second, AuthG2RequestBudget)
	}
	// The budget itself stays inside the window the design needs: long
	// enough for a healthy read, short of the 5s pool connect timeout so a
	// stalled handshake ends on the budget (api/auth_g2_budget.go).
	if AuthG2RequestBudget < 2*time.Second || AuthG2RequestBudget >= 5*time.Second {
		t.Fatalf("AuthG2RequestBudget = %s, want in [2s, 5s)", AuthG2RequestBudget)
	}
}

// recordingDeadlineLibrary records the deadline its request carried.
type recordingDeadlineLibrary struct {
	saw  bool
	left time.Duration
}

func (l *recordingDeadlineLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var deadline time.Time
	deadline, l.saw = r.Context().Deadline()
	l.left = time.Until(deadline)
	w.WriteHeader(http.StatusNoContent)
}
