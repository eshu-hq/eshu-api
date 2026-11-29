// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

// Auth-G4 write budget (eshu-hq/eshu-api#569, G4 ruling section 7): the
// six G4 writes run under the same lane deadline as every auth wave, but a
// write the library committed after the deadline must never be replaced: a
// late 2xx passes through verbatim, and any other late answer becomes the
// lane's outcome-unknown 503, which carries no Retry-After. The GET list
// keeps the G2 retryable 503.

// g4Writes are the six G4 write probes (exact spellings and twins).
func g4Writes() []g2Probe {
	var out []g2Probe
	for _, p := range g4Probes() {
		if p.method != http.MethodGet {
			out = append(out, p)
		}
	}
	return out
}

// lateCommitLibrary waits for its request context to end, the way a
// library whose store committed just as the lane deadline passed would,
// and then answers a 2xx with its own Set-Cookie and body.
type lateCommitLibrary struct {
	status int
}

const g4LateBody = "{\"api_token\":\"esk_late_secret\",  \"token_id\":\"tok-new\"}\n"

func (l *lateCommitLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
	w.Header().Set("Set-Cookie", "__Host-eshu_session=minted; Path=/; Secure; HttpOnly")
	w.Header().Set("Content-Type", "application/x-library")
	w.Header().Set("Cache-Control", "no-store")
	if l.status != 0 {
		w.WriteHeader(l.status)
	}
	if l.status != http.StatusNoContent {
		_, _ = w.Write([]byte(g4LateBody))
	}
}

// g4BudgetServer is a flag-ON server with G4 library lib, the short test
// budget, and a JSON logger into logs.
func g4BudgetServer(t *testing.T, lib http.Handler, logs *bytes.Buffer) *Server {
	t.Helper()
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(logs, nil)))
	srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).WithAuthG4Library(lib)
	srv.authG2Budget = g2TestBudget
	return srv
}

// TestAuthG4WriteBudgetPassesCommitted2xxAfterExpiry pins the write rule:
// a library 2xx (an explicit 201 or 204, or an implicit 200) first
// committed after the budget passes through with its status, headers
// (Set-Cookie included), and body verbatim, never the lane 503, and files
// local_ok with failure=late_commit.
func TestAuthG4WriteBudgetPassesCommitted2xxAfterExpiry(t *testing.T) {
	for _, status := range []int{http.StatusCreated, http.StatusNoContent, 0} {
		for _, p := range g4Writes() {
			var logs bytes.Buffer
			srv := g4BudgetServer(t, &lateCommitLibrary{status: status}, &logs)
			rec := g2Serve(srv, p.method, p.path, func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "valid"})
			})
			want := status
			if want == 0 {
				want = http.StatusOK
			}
			wantBody := g4LateBody
			if status == http.StatusNoContent {
				wantBody = "" // a 204 carries no body
			}
			if rec.Code != want || rec.Body.String() != wantBody {
				t.Errorf("%s %s late %d = %d %q, want the library answer verbatim", p.method, p.path, want, rec.Code, rec.Body.String())
			}
			h := rec.Header()
			if h.Get("Set-Cookie") == "" || h.Get("Content-Type") != "application/x-library" || h.Get("Cache-Control") != "no-store" {
				t.Errorf("%s %s late %d headers = %v, want the library headers verbatim", p.method, p.path, want, h)
			}
			if h.Get("Retry-After") != "" {
				t.Errorf("%s %s late %d carries Retry-After %q", p.method, p.path, want, h.Get("Retry-After"))
			}
			line := g2RequestLine(t, &logs)
			if line["outcome"] != outcomeLocalOK || line["failure"] != reasonLateCommit {
				t.Errorf("%s %s late %d log outcome=%v failure=%v, want %s %s",
					p.method, p.path, want, line["outcome"], line["failure"], outcomeLocalOK, reasonLateCommit)
			}
		}
	}
}

// TestAuthG4WriteBudgetUnknownOutcomeHasNoRetryAfter pins the other half:
// a write whose first commit after the budget is not a 2xx (the library's
// false 401, a 5xx, or no answer at all) answers 503 backend_unavailable
// with the fixed outcome-unknown message and NO Retry-After, drops every
// header the library set, keeps the lane-entry correlation ID, and files
// local_unknown_outcome_503 with failure=outcome_unknown.
func TestAuthG4WriteBudgetUnknownOutcomeHasNoRetryAfter(t *testing.T) {
	libs := map[string]http.Handler{
		"false 401": &stallingLibrary{headersFirst: true},
		"late 500": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Set-Cookie", "__Host-eshu_session=; Max-Age=0")
			<-r.Context().Done()
			w.WriteHeader(http.StatusInternalServerError)
		}),
		"late retryable 503": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
		}),
		"silent": http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }),
	}
	for name, lib := range libs {
		for _, p := range g4Writes() {
			var logs bytes.Buffer
			rec := g2Serve(g4BudgetServer(t, lib, &logs), p.method, p.path, func(*http.Request) {})
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s %s [%s] = %d %q, want the outcome-unknown 503", p.method, p.path, name, rec.Code, rec.Body.String())
			}
			for _, k := range []string{"Retry-After", "Set-Cookie", "Www-Authenticate", "Cache-Control"} {
				if v := rec.Header().Values(k); len(v) != 0 {
					t.Errorf("%s %s [%s] carries %s=%v, want none", p.method, p.path, name, k, v)
				}
			}
			if got := rec.Header().Get(correlationHeader); got != "corr-g2" {
				t.Errorf("%s %s [%s] %s = %q, want the lane-entry corr-g2", p.method, p.path, name, correlationHeader, got)
			}
			var body errorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("%s %s [%s] body %q: %v", p.method, p.path, name, rec.Body.String(), err)
			}
			if body.ErrorCode != backendUnavailableCode || body.Message != authG4UnknownOutcomeMessage ||
				body.CorrelationID != "corr-g2" || body.Details["reason"] != reasonOutcomeUnknown {
				t.Errorf("%s %s [%s] body = %+v, want backend_unavailable %q reason %s", p.method, p.path, name, body, authG4UnknownOutcomeMessage, reasonOutcomeUnknown)
			}
			if !strings.Contains(authG4UnknownOutcomeMessage, "outcome unknown, verify before retrying") {
				t.Errorf("message %q does not tell the caller to verify before retrying", authG4UnknownOutcomeMessage)
			}
			line := g2RequestLine(t, &logs)
			if line["outcome"] != outcomeLocalUnknown || line["failure"] != reasonOutcomeUnknown || line["retry_after"] == true {
				t.Errorf("%s %s [%s] log outcome=%v failure=%v retry_after=%v, want %s %s false",
					p.method, p.path, name, line["outcome"], line["failure"], line["retry_after"], outcomeLocalUnknown, reasonOutcomeUnknown)
			}
		}
	}
}

// TestAuthG4WriteBudgetNeverTouchesAnAnswerCommittedInTime pins
// pass-through on a write: a library answer committed before the budget
// keeps its status, headers, and every byte, bytes written after expiry
// included, and files local_ok with no failure.
func TestAuthG4WriteBudgetNeverTouchesAnAnswerCommittedInTime(t *testing.T) {
	late := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-library")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("early;"))
		<-r.Context().Done()
		_, _ = w.Write([]byte("late"))
	})
	var logs bytes.Buffer
	rec := g2Serve(g4BudgetServer(t, late, &logs), http.MethodPost, "/api/v0/auth/local/api-tokens", func(*http.Request) {})
	if rec.Code != http.StatusBadRequest || rec.Body.String() != "early;late" || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("committed-in-time write = %d %q %v, want the library 400 bytes untouched", rec.Code, rec.Body.String(), rec.Header())
	}
	if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalOK || line["failure"] != "" {
		t.Fatalf("log outcome=%v failure=%v, want local_ok and no failure", line["outcome"], line["failure"])
	}
}

// TestAuthG4ListKeepsRetryable503 pins that the GET list, a read, keeps
// the G2 retryable 503 on expiry (with Retry-After), and that a late 2xx
// on it is replaced like any G2 read.
func TestAuthG4ListKeepsRetryable503(t *testing.T) {
	for _, lib := range []http.Handler{&stallingLibrary{}, &lateCommitLibrary{status: http.StatusOK}} {
		for _, path := range []string{"/api/v0/auth/local/api-tokens", "/api/v0/auth/local/api-tokens/"} {
			var logs bytes.Buffer
			rec := g2Serve(g4BudgetServer(t, lib, &logs), http.MethodGet, path, func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "valid"})
			})
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != authG2BudgetRetryAfter ||
				!strings.Contains(rec.Body.String(), authG2BudgetMessage) {
				t.Errorf("GET %s after expiry = %d %q %v, want the lane retryable 503", path, rec.Code, rec.Body.String(), rec.Header())
			}
			if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalRetryable || line["failure"] != reasonTimeout {
				t.Errorf("GET %s log outcome=%v failure=%v, want %s %s", path, line["outcome"], line["failure"], outcomeLocalRetryable, reasonTimeout)
			}
		}
	}
}
