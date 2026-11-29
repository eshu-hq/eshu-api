// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// stallLibraryUnavailable is the library's own retryable 503 text for a
// credential its identity store could not evaluate
// (querycontract.ErrIdentityStoreUnavailable). The library keeps it in an
// internal package, so TestStallLibraryTextMatchesPinnedLibrary proves it
// against the pinned source instead of trusting this copy.
const stallLibraryUnavailable = "identity store temporarily unavailable; retry shortly"

// stallEdge is the window just before the request budget in which a
// library-native answer to a cookie request is accepted (see
// stallAnswerProblems).
const stallEdge = 250 * time.Millisecond

// stallLibraryUnauthenticated is the body marker of the library's bare 401
// for a credential it could not resolve.
const stallLibraryUnauthenticated = `"unauthenticated"`

// stallAnswerProblems judges one answer to a stalled-store request. cred is
// the credential class ("cookie", "shared_key", "scoped_token"); answered is
// how long after the request started the answer was first written (the
// first WriteHeader or Write), not when ServeHTTP returned: on a loaded
// runner the return can trail the write by many milliseconds. The contract
// is a retryable 503 with Retry-After, committed inside the budget plus
// slack, whose body is the lane's backend_unavailable or the library's own
// identity store unavailable text. A request whose store connection a
// sibling's expiry closed microseconds earlier gets the library's 503
// instead of the lane's (scopedtoken classifies a closed connection as
// ErrIdentityStoreUnavailable): the credential was never judged, so it is
// the same contract.
//
// One more library-native answer exists, for the cookie class only: the
// session resolver answers a bare 401 for any store error, including that
// same closed connection, so a cookie request can get the library's 401 in
// the few milliseconds before its own deadline (core answers it too, with
// no budget at all). It is accepted only when it is committed from
// stallEdge before the budget up to the slack after it (the post-budget
// tail is the same window the 503 answers get), where the sibling
// expiries cluster; a 401 anywhere earlier is a false denial the budget
// must not allow, and a
// shared-key or scoped-token 401 is never accepted. It returns one line per
// violation.
func stallAnswerProblems(cred string, code int, h http.Header, body string, answered time.Duration) []string {
	limit := api.AuthG2RequestBudget + stallSlack
	if cred == "cookie" && code == http.StatusUnauthorized && strings.Contains(body, stallLibraryUnauthenticated) {
		var out []string
		if answered < api.AuthG2RequestBudget-stallEdge {
			out = append(out, "cookie 401 at "+answered.String()+", earlier than the "+stallEdge.String()+" edge before the budget: a false denial")
		}
		if answered > limit {
			out = append(out, "took "+answered.String()+", want under "+limit.String())
		}
		return out
	}
	if code != http.StatusServiceUnavailable {
		return []string{"status " + http.StatusText(code) + ", want a retryable 503"}
	}
	var out []string
	if h.Get("Retry-After") == "" {
		out = append(out, "503 has no Retry-After")
	}
	if !strings.Contains(body, `"backend_unavailable"`) && !strings.Contains(body, stallLibraryUnavailable) {
		out = append(out, "body is neither backend_unavailable nor the library's identity store unavailable text")
	}
	if answered > limit {
		out = append(out, "took "+answered.String()+", want under "+limit.String())
	}
	return out
}

// TestStallAnswerContract pins the judge itself with canned answers, so
// the library-text branch is exercised on every run, not only on a loaded
// runner that happens to hit the race.
func TestStallAnswerContract(t *testing.T) {
	retry := http.Header{"Retry-After": {"1"}}
	lane := `{"error":{"code":"backend_unavailable"}}`
	lib := `{"detail":"` + stallLibraryUnavailable + `","error":"Service Unavailable"}`
	unauth := `{"correlation_id":"c","error_code":"unauthenticated","message":"authentication is required"}`
	budget := api.AuthG2RequestBudget
	cases := []struct {
		name     string
		cred     string
		code     int
		h        http.Header
		body     string
		answered time.Duration
		bad      bool
	}{
		{"lane 503", "scoped_token", 503, retry, lane, budget, false},
		{"library 503", "scoped_token", 503, retry, lib, budget, false},
		{"library 503 without Retry-After", "scoped_token", 503, http.Header{}, lib, budget, true},
		{"lane 503 without Retry-After", "cookie", 503, http.Header{}, lane, budget, true},
		{"other 503 body", "shared_key", 503, retry, `{"error":"x"}`, budget, true},
		{"false 401", "scoped_token", 401, retry, `{"error":"Unauthorized"}`, budget, true},
		{"200", "cookie", 200, retry, lane, budget, true},
		{"too slow", "cookie", 503, retry, lane, budget + stallSlack + time.Second, true},
		// The cookie-class library 401 at the budget edge (issue #561).
		{"cookie library 401 just after the budget", "cookie", 401, http.Header{}, unauth, budget + 20*time.Millisecond, false},
		{"cookie library 401 just before the budget", "cookie", 401, http.Header{}, unauth, budget - 10*time.Millisecond, false},
		{"cookie library 401 at the edge limit", "cookie", 401, http.Header{}, unauth, budget - stallEdge, false},
		{"cookie library 401 well before the budget", "cookie", 401, http.Header{}, unauth, budget - stallEdge - time.Millisecond, true},
		{"cookie library 401 after the slack", "cookie", 401, http.Header{}, unauth, budget + stallSlack + time.Millisecond, true},
		{"shared key library 401 at the budget", "shared_key", 401, http.Header{}, unauth, budget, true},
		{"scoped token library 401 at the budget", "scoped_token", 401, http.Header{}, unauth, budget, true},
		{"cookie 401 with another body", "cookie", 401, http.Header{}, `{"error":"x"}`, budget, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stallAnswerProblems(tc.cred, tc.code, tc.h, tc.body, tc.answered)
			if (len(got) > 0) != tc.bad {
				t.Errorf("problems = %v, want bad=%v", got, tc.bad)
			}
		})
	}
}

// TestStallLibraryTextMatchesPinnedLibrary proves stallLibraryUnavailable
// is the real text the pinned library answers, and that the library marks
// it retryable (which is what adds Retry-After), by reading the pinned
// module source. A library bump that rewords it turns this red instead of
// silently reviving the stall-test flake.
func TestStallLibraryTextMatchesPinnedLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("go list the pinned library module: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	src, err := os.ReadFile(filepath.Join(dir, "internal/query/querycontract/identity_unavailable.go"))
	if err != nil {
		t.Fatalf("read the library source: %v", err)
	}
	text := string(src)
	if !strings.Contains(text, `errors.New("`+stallLibraryUnavailable+`")`) {
		t.Errorf("the pinned library no longer defines ErrIdentityStoreUnavailable as %q", stallLibraryUnavailable)
	}
	if !strings.Contains(text, "retryable: true") {
		t.Error("the pinned library's identity store unavailable envelope is no longer marked retryable")
	}
}
