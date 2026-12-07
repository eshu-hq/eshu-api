// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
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
			if got := waveBudgetExpired(tc.ctx()); got != tc.want {
				t.Errorf("waveBudgetExpired(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
