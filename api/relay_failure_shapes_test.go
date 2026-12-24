// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
)

// TestDispatchFailureShapes_ClassifierPinsTimeout pins the socket-free
// classifier mapping used for local readiness failures and closed error
// details: timeouts map to timeout, refused connections map apart, and
// everything else is other.
func TestDispatchFailureShapes_ClassifierPinsTimeout(t *testing.T) {
	t.Parallel()

	timeoutURL := &url.Error{Op: "Get", URL: "http://core.invalid/", Err: context.DeadlineExceeded}
	refusedURL := &url.Error{Op: "Get", URL: "http://core.invalid/", Err: syscall.ECONNREFUSED}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"url timeout", timeoutURL, reasonTimeout},
		{"context deadline", context.DeadlineExceeded, reasonTimeout},
		{"os deadline", os.ErrDeadlineExceeded, reasonTimeout},
		{"timeout prose", errors.New("Client.Timeout exceeded"), reasonTimeout},
		{"refused errno", syscall.ECONNREFUSED, reasonConnectionRefused},
		{"refused url", refusedURL, reasonConnectionRefused},
		{"refused prose", errors.New("connect: connection refused"), reasonConnectionRefused},
		{"cancel", context.Canceled, reasonOther},
		{"other", errors.New("tls: first record does not look like a handshake"), reasonOther},
	} {
		if got := dispatchFailureReason(tc.err); got != tc.want {
			t.Errorf("%s: reason = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestDispatchFailureShapes_UnconfiguredNamesReason pins local fail-closed
// dispatch: answers the standing 503 with details.reason unconfigured
// and no Retry-After.
func TestDispatchFailureShapes_UnconfiguredNamesReason(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	req := httptest.NewRequest(http.MethodPost, "/api/v0/repositories", nil)
	rec := httptest.NewRecorder()
	srv.dispatch(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (standing fail-closed contract)", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want absent (permanent 503)", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"reason":"unconfigured"`) {
		t.Errorf("body = %q, want details.reason unconfigured", body)
	}
}

// TestDispatchFailureShapes_EnvelopeAndLogField pins the envelope 503 and
// structured log line for unconfigured fallback routes under P8.
func TestDispatchFailureShapes_EnvelopeAndLogField(t *testing.T) {
	t.Parallel()

	var logs strings.Builder
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	req := authedRequest("GET", "/api/v0/unrouted-fallback-probe")
	req.Header.Set("Accept", EnvelopeMIME)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want absent (permanent 503)", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"code":"backend_unavailable"`) || !strings.Contains(body, `"reason":"unconfigured"`) {
		t.Errorf("body = %q, want backend_unavailable with reason unconfigured", body)
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("log lines = %d, want 1 structured line", len(lines))
	}
	if !strings.Contains(lines[0], `"failure":"unconfigured"`) || !strings.Contains(lines[0], `"outcome":"local_503"`) {
		t.Errorf("log line = %s, want failure=unconfigured and outcome=local_503", lines[0])
	}
}
