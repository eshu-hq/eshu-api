// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

// Caller-deadline parity for the findings lane (arbiter ruling recorded
// in docs/decisions/secrets-iam-graph-errors.md, "Deadlines inside the
// graph leg"): pinned core's reader consults the parent context first,
// so a plain caller deadline that expires inside the graph leg surfaces
// as a raw context.DeadlineExceeded and the handler answers its fixed
// 500. A runner derived WithCoreCallerDeadline mirrors that; the
// default runner (impact) keeps the bridged deadline face.

import (
	"context"
	"errors"
	"testing"
	"time"
)

// stalledRunner builds a runner over a fake whose every statement
// blocks until its context ends. policy derives the core caller-deadline
// runner; readTimeout, when non-zero, shortens the statement budget.
func stalledRunner(t *testing.T, policy bool, readTimeout time.Duration) (*QueryRunner, *fakeFactory) {
	t.Helper()
	fake := &fakeFactory{block: make(chan struct{})}
	q := newTestQueryRunner(t, fake)
	if readTimeout > 0 {
		q.readTimeout = readTimeout
	}
	if policy {
		q = q.WithCoreCallerDeadline()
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
		policy      bool
		readTimeout time.Duration
		ctx         func() (context.Context, context.CancelFunc)
		check       func(*testing.T, error)
	}{
		{
			name: "default runner bridges a plain caller deadline",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 20*time.Millisecond)
			},
			check: wantDeadlineFace,
		},
		{
			name:   "policy runner keeps a plain caller deadline raw",
			policy: true,
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 20*time.Millisecond)
			},
			check: wantRawDeadline,
		},
		{
			name:        "policy runner bridges its own statement budget",
			policy:      true,
			readTimeout: 20 * time.Millisecond,
			ctx:         func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
			check:       wantDeadlineFace,
		},
		{
			name:        "policy runner bridges its budget inside a live caller deadline",
			policy:      true,
			readTimeout: 20 * time.Millisecond,
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 5*time.Second)
			},
			check: wantDeadlineFace,
		},
		{
			name:   "policy runner bridges core's bounded graph read budget",
			policy: true,
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeoutCause(context.Background(), 20*time.Millisecond, errors.New(coreTextBoundedBudget))
			},
			check: wantDeadlineFace,
		},
		{
			name:   "policy runner keeps a caller cancel a cancel",
			policy: true,
			ctx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				time.AfterFunc(20*time.Millisecond, cancel)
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
			q, fake := stalledRunner(t, tc.policy, tc.readTimeout)
			ctx, cancel := tc.ctx()
			defer cancel()
			start := time.Now()
			_, err := q.Run(ctx, stmt, nil)
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Fatalf("Run took %v, want the 20ms bound", elapsed)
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
// session; the default runner still bridges it.
func TestQueryRunner_CoreCallerDeadlineAlreadyExpired(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	q, fake := stalledRunner(t, true, 0)
	_, err := q.Run(ctx, "MATCH (n) RETURN n", nil)
	wantRawDeadline(t, err)
	if got := fake.sessionsOpened(); got != 0 {
		t.Fatalf("sessions opened = %d, want 0", got)
	}

	def, _ := stalledRunner(t, false, 0)
	_, err = def.Run(ctx, "MATCH (n) RETURN n", nil)
	wantDeadlineFace(t, err)
}

// TestQueryRunner_CoreCallerDeadlineDuringSlotWait pins the wait path:
// a policy leg whose plain caller deadline expires while it waits for
// the shared slot answers raw and opens no session.
func TestQueryRunner_CoreCallerDeadlineDuringSlotWait(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	holder, waiter := waitPair(t, fake)
	waiter = waiter.WithCoreCallerDeadline()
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

// TestQueryRunner_WithCoreCallerDeadlineDerives pins the derivation: a
// nil receiver stays nil, the source runner is not mutated (it still
// bridges), and the derived runner shares the sessions, slots and span
// name.
func TestQueryRunner_WithCoreCallerDeadlineDerives(t *testing.T) {
	t.Parallel()

	var nilRunner *QueryRunner
	if got := nilRunner.WithCoreCallerDeadline(); got != nil {
		t.Fatalf("nil WithCoreCallerDeadline = %v, want nil", got)
	}

	fake := &fakeFactory{}
	src, err := NewSource(fake, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	base := src.QueryRunner().WithSpanName(FindingsSpanName)
	derived := base.WithCoreCallerDeadline()
	if derived == base || base.callerDeadlineRaw {
		t.Fatal("WithCoreCallerDeadline must return a new runner and leave the source unchanged")
	}
	if !derived.callerDeadlineRaw || derived.slots != base.slots || derived.slots != src.query.slots {
		t.Fatal("derived runner must carry the policy and share the source's slots")
	}
	if derived.sessions != base.sessions || derived.storeSpanName() != FindingsSpanName {
		t.Fatal("derived runner must share the sessions and keep the span name")
	}

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = base.Run(ctx, "MATCH (n) RETURN n", nil)
	wantDeadlineFace(t, err)
}

// TestForFindingsLaneAppliesSpanNameAndCallerDeadlinePolicy pins the
// one findings derivation the boot and every findings test fake share:
// the findings span name plus core's caller-deadline policy, on the
// source's own sessions and slots. A plain caller deadline that expires
// before the statement returns the raw context.DeadlineExceeded.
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
	if derived == base || base.callerDeadlineRaw || base.storeSpanName() != ImpactSpanName {
		t.Fatal("ForFindingsLane must return a new runner and leave the source unchanged")
	}
	if !derived.callerDeadlineRaw || derived.storeSpanName() != FindingsSpanName {
		t.Fatalf("derived span %q policy %v, want %q with the core caller-deadline policy",
			derived.storeSpanName(), derived.callerDeadlineRaw, FindingsSpanName)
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
// the graph-entities lane derivation (#229): GraphEntitiesSpanName plus
// core's caller-deadline policy, sharing the source's slots and
// sessions without mutating the source runner.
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
	if derived == base || base.callerDeadlineRaw || base.storeSpanName() != ImpactSpanName {
		t.Fatal("ForGraphEntitiesLane must return a new runner and leave the source unchanged")
	}
	if !derived.callerDeadlineRaw || derived.storeSpanName() != GraphEntitiesSpanName {
		t.Fatalf("derived span %q policy %v, want %q with core caller-deadline policy",
			derived.storeSpanName(), derived.callerDeadlineRaw, GraphEntitiesSpanName)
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
// entities lane derivation (#220/#408): EntitiesSpanName plus core's
// caller-deadline policy, sharing the source's slots and sessions
// without mutating the source runner.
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
	if derived == base || base.callerDeadlineRaw || base.storeSpanName() != ImpactSpanName {
		t.Fatal("ForEntitiesLane must return a new runner and leave the source unchanged")
	}
	if !derived.callerDeadlineRaw || derived.storeSpanName() != EntitiesSpanName {
		t.Fatalf("derived span %q policy %v, want %q with core caller-deadline policy",
			derived.storeSpanName(), derived.callerDeadlineRaw, EntitiesSpanName)
	}
	if derived.slots != src.query.slots || derived.sessions != base.sessions {
		t.Fatal("derived runner must share the source's slots and sessions")
	}

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = derived.Run(ctx, "MATCH (n) RETURN n", nil)
	wantRawDeadline(t, err)
}
