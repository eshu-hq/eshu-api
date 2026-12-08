// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// laggingDeadlineContext is a deterministic stub for the context timer
// delivery lag window (eshu-hq/eshu-api#824): Deadline reports deadline
// while Err reports err, with no coupling between the two, so a test can
// hold the exact state a descheduled goroutine observes when wall-clock
// time is past the deadline but cancellation has not been delivered yet.
type laggingDeadlineContext struct {
	deadline    time.Time
	hasDeadline bool
	err         error
}

// Deadline returns the stub's fixed deadline instant and presence flag.
func (c laggingDeadlineContext) Deadline() (time.Time, bool) { return c.deadline, c.hasDeadline }

// Done returns nil: the stub never delivers cancellation.
func (laggingDeadlineContext) Done() <-chan struct{} { return nil }

// Err returns the stub's fixed error, independent of the deadline.
func (c laggingDeadlineContext) Err() error { return c.err }

// Value returns nil for every key; the stub carries no values.
func (laggingDeadlineContext) Value(any) any { return nil }

// TestWaveBudgetExpired pins the terminal 503 decision input: the budget
// counts as expired once its deadline instant has passed even when the
// sampled Err() is still nil (timer delivery lag, #824), while live,
// absent, and merely-canceled deadlines stay unexpired so non-budget
// lanes behave exactly as before.
func TestWaveBudgetExpired(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		ctx  func() context.Context
		want bool
	}{
		{name: "deadline instant passed but Err nil", ctx: func() context.Context {
			return laggingDeadlineContext{deadline: time.Now().Add(-time.Second), hasDeadline: true}
		}, want: true},
		{name: "deadline instant ahead and Err nil", ctx: func() context.Context {
			return laggingDeadlineContext{deadline: time.Now().Add(time.Hour), hasDeadline: true}
		}, want: false},
		{name: "no deadline", ctx: func() context.Context { return laggingDeadlineContext{} }, want: false},
		{name: "background", ctx: context.Background, want: false},
		{name: "real expired deadline", ctx: func() context.Context {
			expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			t.Cleanup(cancel)
			return expired
		}, want: true},
		{name: "Err deadline exceeded without deadline", ctx: func() context.Context {
			return laggingDeadlineContext{err: context.DeadlineExceeded}
		}, want: true},
		{name: "canceled", ctx: func() context.Context {
			canceled, cancel := context.WithCancel(context.Background())
			cancel()
			return canceled
		}, want: false},
		{name: "nil context", ctx: func() context.Context { return nil }, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := WaveBudgetExpired(tc.ctx()); got != tc.want {
				t.Errorf("WaveBudgetExpired(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// TestWaveBudgetTerminal503OnLaggingDeadline is the terminal-level
// regression for #824: a lane handler that wrote nothing (its 504 was
// suppressed upstream, leaving the status at 0) after the budget
// deadline instant passed, while ctx.Err() still reports nil because
// timer cancellation delivery lags, must receive the terminal's 503
// backend_unavailable timeout answer instead of falling through to an
// implicit 200. serveWaveComputeLocalAs derives its budget context
// with context.WithTimeout, so this lag state cannot be held
// deterministically through the full handler; the test drives the
// extracted post-handler decision (writeWaveBudgetExpiry503) through
// the real status writers both terminal branches use.
func TestWaveBudgetTerminal503OnLaggingDeadline(t *testing.T) {
	t.Parallel()

	const budgetMessage = "eshu-api: the wave compute library did not answer within the request budget; retry"

	assertBudget503 := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d body = %q, want 503", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Retry-After"); got != "1" {
			t.Errorf("Retry-After = %q, want 1", got)
		}
		if body := rec.Body.String(); !strings.Contains(body, "backend_unavailable") || !strings.Contains(body, `"reason":"timeout"`) {
			t.Errorf("body = %q, want backend_unavailable with reason timeout", body)
		}
	}

	t.Run("supply chain writer with lagging deadline answers 503", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		sw := &supplyChainStatusWriter{ResponseWriter: rec}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/catalog", nil)
		lagCtx := laggingDeadlineContext{deadline: time.Now().Add(-time.Second), hasDeadline: true}
		writeWaveBudgetExpiry503(sw, req, sw.status, lagCtx, budgetMessage)
		assertBudget503(t, rec)
		if sw.status != http.StatusServiceUnavailable || !sw.retryAfter {
			t.Errorf("writer status = %d retryAfter = %v, want 503 with Retry-After recorded", sw.status, sw.retryAfter)
		}
	})

	t.Run("code flow writer with lagging deadline answers 503", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		sw := &codeFlowLocalStatusWriter{ResponseWriter: rec}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/catalog", nil)
		lagCtx := laggingDeadlineContext{deadline: time.Now().Add(-time.Second), hasDeadline: true}
		writeWaveBudgetExpiry503(sw, req, sw.status, lagCtx, budgetMessage)
		assertBudget503(t, rec)
		if sw.status != http.StatusServiceUnavailable || !sw.retryAfter {
			t.Errorf("writer status = %d retryAfter = %v, want 503 with Retry-After recorded", sw.status, sw.retryAfter)
		}
	})

	for _, tc := range []struct {
		name   string
		ctx    func() context.Context
		status int
	}{
		{name: "live deadline with nothing written stays silent", ctx: func() context.Context {
			return laggingDeadlineContext{deadline: time.Now().Add(time.Hour), hasDeadline: true}
		}, status: 0},
		{name: "no budget context with nothing written stays silent", ctx: context.Background, status: 0},
		{name: "lagging deadline after a written 504 stays silent", ctx: func() context.Context {
			return laggingDeadlineContext{deadline: time.Now().Add(-time.Second), hasDeadline: true}
		}, status: http.StatusGatewayTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			sw := &supplyChainStatusWriter{ResponseWriter: rec, status: tc.status}
			req := httptest.NewRequest(http.MethodPost, "/api/v0/relationships/catalog", nil)
			writeWaveBudgetExpiry503(sw, req, sw.status, tc.ctx(), budgetMessage)
			if rec.Body.Len() != 0 {
				t.Errorf("body = %q, want nothing written", rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Errorf("Retry-After = %q, want unset", got)
			}
			if sw.status != tc.status {
				t.Errorf("writer status = %d, want untouched %d", sw.status, tc.status)
			}
		})
	}
}
