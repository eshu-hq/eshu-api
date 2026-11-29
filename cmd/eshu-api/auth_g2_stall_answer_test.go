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

// stallAnswerProblems judges one answer to a stalled-store request: a
// retryable 503 with Retry-After inside the budget plus slack, whose body
// is the lane's backend_unavailable or the library's own identity store
// unavailable text. A request whose store connection a sibling's expiry
// closed microseconds earlier gets the library's 503 instead of the lane's
// (scopedtoken classifies a closed connection as
// ErrIdentityStoreUnavailable): the credential was never judged, so it is
// the same contract. Under -race on a loaded runner about 3 of 10 runs saw
// it on the scoped-token class. It returns one line per violation.
func stallAnswerProblems(code int, h http.Header, body string, elapsed time.Duration) []string {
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
	if limit := api.AuthG2RequestBudget + stallSlack; elapsed > limit {
		out = append(out, "took "+elapsed.String()+", want under "+limit.String())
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
	cases := []struct {
		name    string
		code    int
		h       http.Header
		body    string
		elapsed time.Duration
		bad     bool
	}{
		{"lane 503", 503, retry, lane, 4 * time.Second, false},
		{"library 503", 503, retry, lib, 4 * time.Second, false},
		{"library 503 without Retry-After", 503, http.Header{}, lib, 4 * time.Second, true},
		{"lane 503 without Retry-After", 503, http.Header{}, lane, 4 * time.Second, true},
		{"other 503 body", 503, retry, `{"error":"x"}`, 4 * time.Second, true},
		{"false 401", 401, retry, `{"error":"Unauthorized"}`, 4 * time.Second, true},
		{"200", 200, retry, lane, 4 * time.Second, true},
		{"too slow", 503, retry, lane, api.AuthG2RequestBudget + stallSlack + time.Second, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stallAnswerProblems(tc.code, tc.h, tc.body, tc.elapsed)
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
