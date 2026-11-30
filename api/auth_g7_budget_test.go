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

// Auth-G7 lane (eshu-hq/eshu-api#606, G6/G7 ruling section 7): the G7
// login routes run under the same lane deadline as every auth wave, but a
// login the library finished after the deadline must never be replaced: a
// late 2xx OR 3xx passes through verbatim (the SAML ACS answers a 303 that
// carries the session and CSRF cookies), and any other late answer becomes
// the outcome-unknown 503 with no Retry-After. SAML metadata (#193), a
// pure GET, keeps the G2 retryable 503.

// g7LaneLibrary is a laneLibrary that also records whether each request
// reached it through the G7 lane's writer (authG7Writer).
type g7LaneLibrary struct {
	laneLibrary
	g7 []bool
}

func (l *g7LaneLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, g7 := w.(*authG7Writer)
	l.mu.Lock()
	l.g7 = append(l.g7, g7)
	l.mu.Unlock()
	l.laneLibrary.ServeHTTP(w, r)
}

func (l *g7LaneLibrary) g7Lanes() []bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]bool(nil), l.g7...)
}

// g7Writes are the two G7a login probes that ride the G7 writer.
func g7Writes() []g2Probe {
	var out []g2Probe
	for _, p := range g7aProbes() {
		if !strings.HasSuffix(p.path, "/metadata") {
			out = append(out, p)
		}
	}
	return out
}

// g7MetadataPath is the #193 probe path.
const g7MetadataPath = "/api/v0/auth/saml/providers/pc-g7a/metadata"

// g7LateBody is a late ACS JSON session answer.
const g7LateBody = "{\"csrf_token\":\"late-csrf\",  \"auth\":{\"mode\":\"browser_session\"}}\n"

// g7LateLibrary waits for its request context to end, the way a library
// whose session insert committed just as the lane deadline passed would,
// and then answers status with two Set-Cookie headers, a Location, and a
// body.
type g7LateLibrary struct {
	status int
}

func (l *g7LateLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
	h := w.Header()
	h.Add("Set-Cookie", "__Host-eshu_session=minted-late; Path=/; Secure; HttpOnly")
	h.Add("Set-Cookie", "__Host-eshu_csrf=minted-csrf; Path=/; Secure")
	h.Set("Location", "/console/after-login")
	h.Set("Content-Type", "application/x-library")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(l.status)
	_, _ = w.Write([]byte(g7LateBody))
}

// g7BudgetServer is a flag-ON server with G7a library lib, the short test
// budget, and a JSON logger into logs.
func g7BudgetServer(t *testing.T, lib http.Handler, logs *bytes.Buffer) *Server {
	t.Helper()
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(logs, nil)))
	srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).WithAuthG7aLibrary(lib)
	srv.authG2Budget = g2TestBudget
	return srv
}

// TestAuthG7Late3xxPassesWithCookiesIntact pins the G7 rule: a library 3xx
// (the ACS 303 and the login 302) or 2xx (the ACS 201 JSON session) first
// committed after the budget passes through with its status, both
// Set-Cookie headers, the Location, and the body verbatim, never the lane
// 503 and never Retry-After, and files local_ok with failure=late_commit.
func TestAuthG7Late3xxPassesWithCookiesIntact(t *testing.T) {
	for _, status := range []int{http.StatusSeeOther, http.StatusFound, http.StatusCreated} {
		for _, p := range g7Writes() {
			var logs bytes.Buffer
			rec := g2Serve(g7BudgetServer(t, &g7LateLibrary{status: status}, &logs), p.method, p.path, func(*http.Request) {})
			if rec.Code != status || rec.Body.String() != g7LateBody {
				t.Errorf("%s %s late %d = %d %q, want the library answer verbatim", p.method, p.path, status, rec.Code, rec.Body.String())
			}
			h := rec.Header()
			cookies := h.Values("Set-Cookie")
			if len(cookies) != 2 || !strings.Contains(cookies[0], "minted-late") || !strings.Contains(cookies[1], "minted-csrf") {
				t.Errorf("%s %s late %d Set-Cookie = %v, want both library cookies verbatim", p.method, p.path, status, cookies)
			}
			if h.Get("Location") != "/console/after-login" || h.Get("Content-Type") != "application/x-library" || h.Get("Cache-Control") != "no-store" {
				t.Errorf("%s %s late %d headers = %v, want the library headers verbatim", p.method, p.path, status, h)
			}
			if h.Get("Retry-After") != "" {
				t.Errorf("%s %s late %d carries Retry-After %q", p.method, p.path, status, h.Get("Retry-After"))
			}
			line := g2RequestLine(t, &logs)
			if line["outcome"] != outcomeLocalOK || line["failure"] != reasonLateCommit {
				t.Errorf("%s %s late %d log outcome=%v failure=%v, want %s %s",
					p.method, p.path, status, line["outcome"], line["failure"], outcomeLocalOK, reasonLateCommit)
			}
		}
	}
}

// TestAuthG7LateErrorIsOutcomeUnknown503 pins the other half: a login
// whose first commit after the budget is neither 2xx nor 3xx (the
// library's false 401, a 400 or 500 from a store call that hit the
// deadline, or a late retryable 503) answers 503 backend_unavailable with
// the fixed outcome-unknown message and NO Retry-After, drops every header
// the library set, keeps the lane-entry correlation ID, and files
// local_unknown_outcome_503 with failure=outcome_unknown.
func TestAuthG7LateErrorIsOutcomeUnknown503(t *testing.T) {
	late := func(status int) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Set-Cookie", "__Host-eshu_session=; Max-Age=0")
			<-r.Context().Done()
			if status == http.StatusServiceUnavailable {
				w.Header().Set("Retry-After", "1")
			}
			w.WriteHeader(status)
		})
	}
	libs := map[string]http.Handler{
		"false 401":          &stallingLibrary{headersFirst: true},
		"late 400":           late(http.StatusBadRequest),
		"late 500":           late(http.StatusInternalServerError),
		"late retryable 503": late(http.StatusServiceUnavailable),
	}
	for name, lib := range libs {
		for _, p := range g7Writes() {
			var logs bytes.Buffer
			rec := g2Serve(g7BudgetServer(t, lib, &logs), p.method, p.path, func(*http.Request) {})
			assertAuthG7UnknownOutcome(t, p.method+" "+p.path+" ["+name+"]", rec)
			line := g2RequestLine(t, &logs)
			if line["outcome"] != outcomeLocalUnknown || line["failure"] != reasonOutcomeUnknown || line["retry_after"] == true {
				t.Errorf("%s %s [%s] log outcome=%v failure=%v retry_after=%v, want %s %s false",
					p.method, p.path, name, line["outcome"], line["failure"], line["retry_after"], outcomeLocalUnknown, reasonOutcomeUnknown)
			}
		}
	}
}

// assertAuthG7UnknownOutcome requires rec to be the G7 outcome-unknown 503.
func assertAuthG7UnknownOutcome(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("%s = %d %q, want the outcome-unknown 503", what, rec.Code, rec.Body.String())
	}
	for _, k := range []string{"Retry-After", "Set-Cookie", "Location", "Www-Authenticate", "Cache-Control"} {
		if v := rec.Header().Values(k); len(v) != 0 {
			t.Errorf("%s carries %s=%v, want none", what, k, v)
		}
	}
	if got := rec.Header().Get(correlationHeader); got != "corr-g2" {
		t.Errorf("%s %s = %q, want the lane-entry corr-g2", what, correlationHeader, got)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s body %q: %v", what, rec.Body.String(), err)
	}
	if body.ErrorCode != backendUnavailableCode || body.Message != authG7UnknownOutcomeMessage ||
		body.CorrelationID != "corr-g2" || body.Details["reason"] != reasonOutcomeUnknown {
		t.Errorf("%s body = %+v, want backend_unavailable %q reason %s", what, body, authG7UnknownOutcomeMessage, reasonOutcomeUnknown)
	}
	if !strings.Contains(authG7UnknownOutcomeMessage, "outcome unknown, verify before retrying") {
		t.Errorf("message %q does not tell the caller to verify before retrying", authG7UnknownOutcomeMessage)
	}
}

// TestAuthG7MetadataKeepsTheRetryable503 pins that SAML metadata, a pure
// GET that writes nothing, keeps the G2 read lane: on expiry it answers the
// retryable 503 with Retry-After, and a late 200 is replaced like any read.
func TestAuthG7MetadataKeepsTheRetryable503(t *testing.T) {
	for _, lib := range []http.Handler{&stallingLibrary{}, &g7LateLibrary{status: http.StatusOK}} {
		var logs bytes.Buffer
		rec := g2Serve(g7BudgetServer(t, lib, &logs), http.MethodGet, g7MetadataPath, func(*http.Request) {})
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != authG2BudgetRetryAfter ||
			!strings.Contains(rec.Body.String(), authG2BudgetMessage) {
			t.Errorf("GET metadata after expiry = %d %q %v, want the lane retryable 503", rec.Code, rec.Body.String(), rec.Header())
		}
		if v := rec.Header().Values("Set-Cookie"); len(v) != 0 {
			t.Errorf("GET metadata after expiry carries Set-Cookie %v", v)
		}
		if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalRetryable || line["failure"] != reasonTimeout {
			t.Errorf("GET metadata log outcome=%v failure=%v, want %s %s", line["outcome"], line["failure"], outcomeLocalRetryable, reasonTimeout)
		}
	}
}

// TestAuthG7ExpiryBeforeAnyWriteStillAnswers pins that a library which
// returns without writing after the budget never yields an implicit empty
// 200: login and ACS answer the outcome-unknown 503, metadata the
// retryable 503.
func TestAuthG7ExpiryBeforeAnyWriteStillAnswers(t *testing.T) {
	silent := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	for _, p := range g7Writes() {
		var logs bytes.Buffer
		rec := g2Serve(g7BudgetServer(t, silent, &logs), p.method, p.path, func(*http.Request) {})
		assertAuthG7UnknownOutcome(t, p.method+" "+p.path+" [silent]", rec)
		if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalUnknown {
			t.Errorf("%s %s [silent] log outcome=%v, want %s", p.method, p.path, line["outcome"], outcomeLocalUnknown)
		}
	}
	var logs bytes.Buffer
	rec := g2Serve(g7BudgetServer(t, silent, &logs), http.MethodGet, g7MetadataPath, func(*http.Request) {})
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != authG2BudgetRetryAfter {
		t.Errorf("GET metadata [silent] = %d %v, want the retryable 503", rec.Code, rec.Header())
	}
}

// TestAuthG7ClientCancelIsNotBudgetExpiry pins that a canceled caller is
// not a budget expiry on the G7 writer: the library's answer passes
// through and the lane files no budget failure.
func TestAuthG7ClientCancelIsNotBudgetExpiry(t *testing.T) {
	for _, p := range g7Writes() {
		var logs bytes.Buffer
		srv := g7BudgetServer(t, &stallingLibrary{}, &logs)
		srv.authG2Budget = time.Hour
		ctx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest(p.method, p.path, nil).WithContext(ctx)
		req.Header.Set("X-Correlation-ID", "corr-g2")
		rec := httptest.NewRecorder()
		time.AfterFunc(g2TestBudget, cancel)
		srv.Handler("").ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != g2LibraryBody {
			t.Errorf("%s %s client cancel = %d %q, want the library answer untouched", p.method, p.path, rec.Code, rec.Body.String())
		}
		if line := g2RequestLine(t, &logs); line["failure"] != "" || line["outcome"] != outcomeLocalOK {
			t.Errorf("%s %s client cancel log outcome=%v failure=%v, want local_ok and no failure", p.method, p.path, line["outcome"], line["failure"])
		}
	}
}

// TestAuthG7InTimeAnswerUntouched pins pass-through on the G7 writer: an
// answer committed before the budget keeps its status, headers, and every
// byte, bytes written after expiry included, and files local_ok with no
// failure.
func TestAuthG7InTimeAnswerUntouched(t *testing.T) {
	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-library")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("early;"))
		<-r.Context().Done()
		_, _ = w.Write([]byte("late"))
	})
	for _, p := range g7Writes() {
		var logs bytes.Buffer
		rec := g2Serve(g7BudgetServer(t, lib, &logs), p.method, p.path, func(*http.Request) {})
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != "early;late" || rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s %s committed in time = %d %q %v, want the library 401 bytes untouched", p.method, p.path, rec.Code, rec.Body.String(), rec.Header())
		}
		if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalOK || line["failure"] != "" {
			t.Errorf("%s %s log outcome=%v failure=%v, want local_ok and no failure", p.method, p.path, line["outcome"], line["failure"])
		}
	}
}

// TestAuthG7ReadRouteClassification pins the one read route of the G7
// lane: only GET on the SAML metadata path takes the read lane; every
// other method and every other G7 path, OIDC and GitHub included, rides
// the G7 writer.
func TestAuthG7ReadRouteClassification(t *testing.T) {
	cases := map[string]bool{
		"GET " + g7MetadataPath:                                 true,
		"GET /api/v0/auth/saml/providers/a%2Fb/metadata":        true,
		"POST " + g7MetadataPath:                                false,
		"GET /api/v0/auth/saml/providers/pc-g7a/login":          false,
		"POST /api/v0/auth/saml/providers/pc-g7a/acs":           false,
		"GET /api/v0/auth/oidc/login":                           false,
		"GET /api/v0/auth/github/callback":                      false,
		"GET /api/v0/auth/saml/providers/metadata":              false,
		"GET /api/v0/auth/admin/provider-configs/p/metadata":    false,
		"GET /api/v0/auth/saml/providers/pc-g7a/metadata/extra": false,
	}
	for spelled, want := range cases {
		method, path, _ := strings.Cut(spelled, " ")
		if got := authG7ReadRoute(httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("authG7ReadRoute(%s) = %v, want %v", spelled, got, want)
		}
	}
}
