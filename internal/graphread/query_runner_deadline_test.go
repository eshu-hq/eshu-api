// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

// Parent-first caller-deadline parity on QueryRunner (eshu-hq/eshu-api#713,
// extending the arbiter ruling in docs/decisions/secrets-iam-graph-errors.md):
// pinned core's reader consults the parent context first, so a plain caller
// deadline that expires inside the graph leg surfaces as a raw
// context.DeadlineExceeded. Parent-first classification is QueryRunner's
// default for every lane.

import (
	"context"
	"errors"
	"testing"
	"time"
)

// stalledRunner builds a runner over a fake whose every statement
// blocks until its context ends. readTimeout, when non-zero, shortens
// the statement budget.
func stalledRunner(t *testing.T, readTimeout time.Duration) (*QueryRunner, *fakeFactory) {
	t.Helper()
	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	q := newTestQueryRunner(t, fake)
	if readTimeout > 0 {
		q = q.WithReadTimeout(readTimeout)
	}
	return q, fake
}

// wantDeadlineFace fails unless err is the bridged deadline face.
func wantDeadlineFace(t *testing.T, err error) {
	t.Helper()
	var coreErr *CoreGraphError
	if !errors.As(err, &coreErr) || err.Error() != coreTextDeadline {
		t.Fatalf("err = %v (%T), want the bridged deadline face", err, err)
	}
}

// wantRawDeadline fails unless err is core's raw caller deadline: a
// context.DeadlineExceeded that no handler Is-check maps to 504.
func wantRawDeadline(t *testing.T, err error) {
	t.Helper()
	var coreErr *CoreGraphError
	if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &coreErr) || err.Error() == coreTextDeadline {
		t.Fatalf("err = %v (%T), want a raw context.DeadlineExceeded", err, err)
	}
}

// TestQueryRunner_CoreCallerDeadlineTable pins the classification on a
// stalled statement for each deadline shape.
func TestQueryRunner_CoreCallerDeadlineTable(t *testing.T) {
	t.Parallel()

	const stmt = "MATCH (n) RETURN n"
	for _, tc := range []struct {
		name        string
		readTimeout time.Duration
		ctx         func(entered <-chan struct{}) (context.Context, context.CancelFunc)
		check       func(*testing.T, error)
	}{
		{
			name: "default runner keeps a plain caller deadline raw",
			ctx: func(<-chan struct{}) (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 50*time.Millisecond)
			},
			check: wantRawDeadline,
		},
		{
			name:        "default runner bridges its own statement budget",
			readTimeout: 20 * time.Millisecond,
			ctx: func(<-chan struct{}) (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			check: wantDeadlineFace,
		},
		{
			name:        "default runner bridges its budget inside a live caller deadline",
			readTimeout: 20 * time.Millisecond,
			ctx: func(<-chan struct{}) (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 5*time.Second)
			},
			check: wantDeadlineFace,
		},
		{
			name: "default runner bridges core's bounded graph read budget",
			ctx: func(<-chan struct{}) (context.Context, context.CancelFunc) {
				return context.WithTimeoutCause(context.Background(), 50*time.Millisecond, errors.New(coreTextBoundedBudget))
			},
			check: wantDeadlineFace,
		},
		{
			name: "default runner keeps a caller cancel a cancel",
			ctx: func(entered <-chan struct{}) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				// Wait for the statement to enter the fake session before
				// canceling so heavy -race scheduling cannot fire cancel
				// prior to session acquisition.
				go func() {
					select {
					case <-entered:
						cancel()
					case <-ctx.Done():
					}
				}()
				return ctx, cancel
			},
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("err = %v, want context.Canceled", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q, fake := stalledRunner(t, tc.readTimeout)
			ctx, cancel := tc.ctx(fake.entered)
			defer cancel()
			start := time.Now()
			_, err := q.Run(ctx, stmt, nil)
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Fatalf("Run took %v, want the bounded timeout", elapsed)
			}
			tc.check(t, err)
			if got := fake.sessionsOpened(); got != 1 {
				t.Fatalf("sessions opened = %d, want 1 (no retry)", got)
			}
		})
	}
}

// TestQueryRunner_CoreCallerDeadlineAlreadyExpired pins the pre-session
// path: an already expired plain caller deadline is raw and opens no
// session, while an already expired core bounded graph-read budget
// bridges to the deadline face.
func TestQueryRunner_CoreCallerDeadlineAlreadyExpired(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	q, fake := stalledRunner(t, 0)
	_, err := q.Run(ctx, "MATCH (n) RETURN n", nil)
	wantRawDeadline(t, err)
	if got := fake.sessionsOpened(); got != 0 {
		t.Fatalf("sessions opened = %d, want 0", got)
	}

	bounded, boundedCancel := context.WithDeadlineCause(
		context.Background(), time.Now().Add(-time.Second), errors.New(coreTextBoundedBudget),
	)
	defer boundedCancel()
	_, err = q.Run(bounded, "MATCH (n) RETURN n", nil)
	wantDeadlineFace(t, err)
	if got := fake.sessionsOpened(); got != 0 {
		t.Fatalf("sessions opened = %d, want 0", got)
	}
}

// TestQueryRunner_CoreCallerDeadlineDuringSlotWait pins the wait path:
// a leg whose plain caller deadline expires while it waits for the
// shared slot answers raw and opens no session.
func TestQueryRunner_CoreCallerDeadlineDuringSlotWait(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	holder, waiter := waitPair(t, fake)
	held := holdSlot(t, fake, holder)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := waiter.Run(ctx, "MATCH (n) RETURN n", nil)
	wantRawDeadline(t, err)
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 (holder only)", got)
	}
	close(fake.block)
	if runErr := <-held; runErr != nil {
		t.Fatalf("holder run: %v", runErr)
	}
}

// TestQueryRunner_WithReadTimeoutDerivesAndClamps pins WithReadTimeout:
// nil stays nil, base is untouched, valid durations tighten the
// statement budget while sharing sessions/slots/span, and <= 0 or
// above ReadTimeout clamps to ReadTimeout.
func TestQueryRunner_WithReadTimeoutDerivesAndClamps(t *testing.T) {
	t.Parallel()

	var nilRunner *QueryRunner
	if got := nilRunner.WithReadTimeout(25 * time.Millisecond); got != nil {
		t.Fatalf("nil WithReadTimeout = %v, want nil", got)
	}

	src, err := NewSource(&fakeFactory{}, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	base := src.QueryRunner().WithSpanName(FindingsSpanName)
	tight := base.WithReadTimeout(35 * time.Millisecond)
	if tight == base || base.readTimeout != ReadTimeout {
		t.Fatal("WithReadTimeout must return a new runner and leave base untouched")
	}
	if tight.readTimeout != 35*time.Millisecond || tight.slots != base.slots || tight.sessions != base.sessions || tight.storeSpanName() != FindingsSpanName {
		t.Fatalf("derived runner = %+v, want 35ms budget sharing slots/sessions/span", tight)
	}
	for _, bad := range []time.Duration{0, -time.Second, ReadTimeout + time.Second} {
		if clamped := base.WithReadTimeout(bad); clamped.readTimeout != ReadTimeout {
			t.Fatalf("WithReadTimeout(%v) = %v, want clamped %v", bad, clamped.readTimeout, ReadTimeout)
		}
	}
}

// TestForFindingsLaneAppliesSpanNameAndCallerDeadlinePolicy pins the
// one findings derivation the boot and every findings test fake share:
// the findings span name on the source's own sessions and slots, with
// QueryRunner's default parent-first caller-deadline policy.
func TestForFindingsLaneAppliesSpanNameAndCallerDeadlinePolicy(t *testing.T) {
	t.Parallel()

	var nilRunner *QueryRunner
	if got := nilRunner.ForFindingsLane(); got != nil {
		t.Fatalf("nil ForFindingsLane = %v, want nil", got)
	}

	src, err := NewSource(&fakeFactory{}, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	base := src.QueryRunner()
	derived := base.ForFindingsLane()
	if derived == base || base.storeSpanName() != ImpactSpanName {
		t.Fatal("ForFindingsLane must return a new runner and leave the source unchanged")
	}
	if derived.storeSpanName() != FindingsSpanName {
		t.Fatalf("derived span %q, want %q", derived.storeSpanName(), FindingsSpanName)
	}
	if derived.slots != src.query.slots || derived.sessions != base.sessions {
		t.Fatal("derived runner must share the source's slots and sessions")
	}

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = derived.Run(ctx, "MATCH (n) RETURN n", nil)
	wantRawDeadline(t, err)
}

// TestForGraphEntitiesLaneAppliesSpanNameAndCallerDeadlinePolicy pins
// the graph-entities lane derivation (#229): GraphEntitiesSpanName,
// sharing the source's slots and sessions without mutating the source
// runner.
func TestForGraphEntitiesLaneAppliesSpanNameAndCallerDeadlinePolicy(t *testing.T) {
	t.Parallel()

	if GraphEntitiesSpanName != "graphread.graph_entities_query" {
		t.Fatalf("GraphEntitiesSpanName = %q", GraphEntitiesSpanName)
	}
	var nilRunner *QueryRunner
	if got := nilRunner.ForGraphEntitiesLane(); got != nil {
		t.Fatalf("nil ForGraphEntitiesLane = %v, want nil", got)
	}

	src, err := NewSource(&fakeFactory{}, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	base := src.QueryRunner()
	derived := base.ForGraphEntitiesLane()
	if derived == base || base.storeSpanName() != ImpactSpanName {
		t.Fatal("ForGraphEntitiesLane must return a new runner and leave the source unchanged")
	}
	if derived.storeSpanName() != GraphEntitiesSpanName {
		t.Fatalf("derived span %q, want %q", derived.storeSpanName(), GraphEntitiesSpanName)
	}
	if derived.slots != src.query.slots || derived.sessions != base.sessions {
		t.Fatal("derived runner must share the source's slots and sessions")
	}

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = derived.Run(ctx, "MATCH (n) RETURN n", nil)
	wantRawDeadline(t, err)
}

// TestForEntitiesLaneAppliesSpanNameAndCallerDeadlinePolicy pins the
// entities lane derivation (#220/#408): EntitiesSpanName, sharing the
// source's slots and sessions without mutating the source runner.
func TestForEntitiesLaneAppliesSpanNameAndCallerDeadlinePolicy(t *testing.T) {
	t.Parallel()

	if EntitiesSpanName != "graphread.entities_query" {
		t.Fatalf("EntitiesSpanName = %q", EntitiesSpanName)
	}
	var nilRunner *QueryRunner
	if got := nilRunner.ForEntitiesLane(); got != nil {
		t.Fatalf("nil ForEntitiesLane = %v, want nil", got)
	}

	src, err := NewSource(&fakeFactory{}, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	base := src.QueryRunner()
	derived := base.ForEntitiesLane()
	if derived == base || base.storeSpanName() != ImpactSpanName {
		t.Fatal("ForEntitiesLane must return a new runner and leave the source unchanged")
	}
	if derived.storeSpanName() != EntitiesSpanName {
		t.Fatalf("derived span %q, want %q", derived.storeSpanName(), EntitiesSpanName)
	}
	if derived.slots != src.query.slots || derived.sessions != base.sessions {
		t.Fatal("derived runner must share the source's slots and sessions")
	}

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = derived.Run(ctx, "MATCH (n) RETURN n", nil)
	wantRawDeadline(t, err)
}
