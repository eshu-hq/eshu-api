// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// TestOutcomeForCodeBundlesStatus pins the dispatch-outcome mapping
// for the bundles lane: a 503 carrying Retry-After files
// local_retryable_503, any other 503 files local_503, and every
// other answer files local_ok.
func TestOutcomeForCodeBundlesStatus(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		status     int
		retryAfter bool
		want       string
	}{
		"plain 503 is local_503":                 {http.StatusServiceUnavailable, false, outcomeLocal503},
		"retry-after 503 is local_retryable_503": {http.StatusServiceUnavailable, true, outcomeLocalRetryable},
		"200 is local_ok":                        {http.StatusOK, false, outcomeLocalOK},
		"500 is local_ok":                        {http.StatusInternalServerError, false, outcomeLocalOK},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sw := &codeFlowLocalStatusWriter{status: tc.status, retryAfter: tc.retryAfter}
			if got := outcomeForCodeBundlesStatus(sw); got != tc.want {
				t.Errorf("status %d retryAfter %v: outcome = %q, want %q", tc.status, tc.retryAfter, got, tc.want)
			}
		})
	}
}
