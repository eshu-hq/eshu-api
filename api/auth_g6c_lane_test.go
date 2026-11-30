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

// Auth-G6c lane hazards (G6/G7 ruling sections 2 and 7): the three
// provider-config reads answer rows derived from the sealed_secret
// ciphertext (has_secret, secret_fingerprint, key_id) and carry the
// revision's configuration verbatim. The lane must never read the request
// body or query, and neither the request log line nor GET /metrics may
// carry a byte of the query, the cookie, the body, or the library's answer.

// g6cCanaries are the secret-shaped strings the request-log test plants in
// the query, cookie, body, headers, and the library answer.
var g6cCanaries = []string{
	"g6c-query-canary-4d2", "g6c-cookie-canary-4d2", "g6c-body-canary-4d2", "g6c-csrf-canary-4d2",
	"g6c-config-canary-4d2", "g6c-fingerprint-canary-4d2", "g6c-keyid-canary-4d2", "g6c-sealed-canary-4d2",
}

// g6cCanaryQuery and g6cCanaryBody are what the client sends; the library
// must receive both byte for byte.
const (
	g6cCanaryQuery = "tenant_id=g6c-query-canary-4d2&limit=1"
	g6cCanaryBody  = `{"sealed_secret":"g6c-sealed-canary-4d2","note":"g6c-body-canary-4d2"}`
)

// g6cLibraryAnswer is a provider-config read answer carrying the canaries
// in the configuration, the fingerprint, and the key_id.
const g6cLibraryAnswer = `{"provider_configs":[{"provider_config_id":"pc-1","configuration":"{\"issuer\":\"g6c-config-canary-4d2\"}",` +
	`"has_secret":true,"secret_fingerprint":"g6c-fingerprint-canary-4d2","key_id":"g6c-keyid-canary-4d2"}],"truncated":false}`

// g6cCheckingLibrary records whether every request reached it with the
// client's query and body intact (the lane read neither), then answers the
// canary-bearing read. late makes it wait for the lane budget first, the
// way a read that finished just as the deadline passed would.
type g6cCheckingLibrary struct {
	late   bool
	mu     sync.Mutex
	intact []bool
}

func (l *g6cCheckingLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	l.mu.Lock()
	l.intact = append(l.intact, string(raw) == g6cCanaryBody && r.URL.RawQuery == g6cCanaryQuery)
	l.mu.Unlock()
	if l.late {
		<-r.Context().Done()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(g6cLibraryAnswer))
}

func (l *g6cCheckingLibrary) seen() []bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]bool(nil), l.intact...)
}

// TestAuthG6cRequestLogNeverCarriesBodyQueryOrSecrets pins the logging
// hazard: on every G6c spelling, served by the library, by a library that
// answers after the budget, and by the unconfigured local 503, the library
// receives the query and body byte for byte, the client gets the library
// bytes verbatim within the budget, exactly one request line is logged per
// request, and
// neither the request log nor GET /metrics carries any canary.
func TestAuthG6cRequestLogNeverCarriesBodyQueryOrSecrets(t *testing.T) {
	for _, leg := range []struct {
		name string
		lib  *g6cCheckingLibrary
	}{{"library", &g6cCheckingLibrary{}}, {"late", &g6cCheckingLibrary{late: true}}, {"unconfigured", nil}} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel)
		if leg.lib != nil {
			srv.WithAuthG6cLibrary(leg.lib)
		}
		if leg.name == "late" {
			srv.authG2Budget = g2TestBudget
		}
		h := srv.Handler("")
		lines := 0
		for _, p := range g6cProbes() {
			req := httptest.NewRequest(p.method, p.path+"?"+g6cCanaryQuery, strings.NewReader(g6cCanaryBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Correlation-ID", "corr-g6c-log")
			req.Header.Set("X-Eshu-CSRF", "g6c-csrf-canary-4d2")
			req.Header.Set("Referer", "https://example.invalid/?q=g6c-query-canary-4d2")
			req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g6c-cookie-canary-4d2"})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			lines++
			// The late leg's answer is the lane's post-expiry rule, pinned
			// elsewhere; here only its log and metrics matter.
			if leg.name == "library" && (rec.Code != http.StatusOK || rec.Body.String() != g6cLibraryAnswer) {
				t.Errorf("%s: %s %s = %d, want the library 200 bytes verbatim", leg.name, p.method, p.path, rec.Code)
			}
		}
		metrics := httptest.NewRecorder()
		h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if got := strings.Count(logs.String(), `"msg":"api request"`); got != lines {
			t.Fatalf("%s: %d api request lines, want %d (one per request)", leg.name, got, lines)
		}
		for i, canary := range g6cCanaries {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("%s: the request log carries canary #%d", leg.name, i)
			}
			if strings.Contains(metrics.Body.String(), canary) {
				t.Errorf("%s: GET /metrics carries canary #%d", leg.name, i)
			}
		}
		if leg.lib == nil {
			continue
		}
		seen := leg.lib.seen()
		if len(seen) != len(g6cProbes()) {
			t.Fatalf("%s: library saw %d requests, want %d", leg.name, len(seen), len(g6cProbes()))
		}
		for i, ok := range seen {
			if !ok {
				t.Errorf("%s: request %d did not reach the library with the query and body intact; the lane read them", leg.name, i)
			}
		}
	}
}

// TestAuthG6cBudgetExpiryAnswersLaneRetryable503 pins that the G6c reads
// take the read lane's budget rule, as every other auth read does
// (TestAuthG3BudgetExpiryAnswersLaneRetryable503): a G6c library that
// first commits after the budget answers the lane's retryable 503 with
// Retry-After, filing local_retryable_503 with failure=timeout, never the
// write lane's outcome-unknown 503 (a read has nothing to verify) and
// never the library's false 401.
func TestAuthG6cBudgetExpiryAnswersLaneRetryable503(t *testing.T) {
	for _, route := range g6cWant {
		_, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "pc-p")
		var logs bytes.Buffer
		srv := g2BudgetServer(t, nil, &logs).WithAuthG6cLibrary(&stallingLibrary{})
		rec := g2Serve(srv, http.MethodGet, path, func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "valid"})
		})
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != authG2BudgetRetryAfter ||
			!strings.Contains(rec.Body.String(), authG2BudgetMessage) {
			t.Errorf("GET %s after expiry = %d Retry-After=%q %q, want the lane retryable 503",
				path, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), reasonOutcomeUnknown) {
			t.Errorf("GET %s after expiry answered the write lane's outcome-unknown 503", path)
		}
		if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalRetryable || line["failure"] != reasonTimeout {
			t.Errorf("GET %s log outcome=%v failure=%v, want %s %s", path, line["outcome"], line["failure"], outcomeLocalRetryable, reasonTimeout)
		}
	}
}
