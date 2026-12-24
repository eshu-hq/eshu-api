// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

// Bounded-wait proofs for the #424 admission flip (arbiter
// ruling (c), Required proof 2 and 3): a QueryRunner leg that
// cannot take a slot waits inside its own statement budget,
// answers the bridged deadline face when the budget expires,
// opens zero sessions when canceled mid-wait, and never makes
// the delta Runner queue behind it — the delta lane keeps its
// fail-fast OverflowError on the same shared semaphore.

import (
	"context"
	"errors"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// waitPair builds two QueryRunners on one one-slot semaphore
// over fake: the holder takes the slot, the waiter contends.
func waitPair(t *testing.T, fake *fakeFactory) (holder, waiter *QueryRunner) {
	t.Helper()
	cfg := smallConfig(t)
	slots := make(chan struct{}, cfg.ConcurrencyCap)
	holder = newQueryRunnerWithSlots(fake, cfg, slots)
	waiter = newQueryRunnerWithSlots(fake, cfg, slots)
	holder.retryDelay = time.Millisecond
	waiter.retryDelay = time.Millisecond
	return holder, waiter
}

// holdSlot starts holder's statement and blocks until it is
// inside the fake session (slot held). The returned release
// closes the fake's block; done yields the holder's error.
func holdSlot(t *testing.T, fake *fakeFactory, holder *QueryRunner) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := holder.Run(context.Background(), "MATCH (n) RETURN n", nil)
		done <- err
	}()
	<-fake.entered
	return done
}

// TestQueryRunner_WaitBoundDeadlineFace pins the wait bound:
// with the only slot held past the waiter's shortened statement
// budget, the queued leg returns the bridged deadline face
// (the handlers' 504), having consumed the budget waiting and
// opened no session — never a hang and never the failed 500.
func TestQueryRunner_WaitBoundDeadlineFace(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	holder, waiter := waitPair(t, fake)
	waiter.readTimeout = 40 * time.Millisecond
	held := holdSlot(t, fake, holder)

	start := time.Now()
	_, err := waiter.Run(context.Background(), "MATCH (n) RETURN n", nil)
	elapsed := time.Since(start)
	if err == nil || err.Error() != coreTextDeadline {
		t.Fatalf("queued leg error = %v, want the bridged deadline face", err)
	}
	if !errors.Is(err, errors.New(coreTextDeadline)) {
		t.Fatal("wait-bound deadline does not satisfy the handler-side Is check")
	}
	if isCoreUnavailable(err) {
		t.Fatal("wait-bound expiry must not be the retryable unavailable verdict")
	}
	if elapsed < 30*time.Millisecond {
		t.Fatalf("queued leg returned in %v: the wait must consume the statement budget (40ms), not refuse at once", elapsed)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("queued leg took %v, want the budget bound, not a hang", elapsed)
	}
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 (holder only): a leg that out-waits its budget opens none", got)
	}
	if got := fake.runCalls(); got != 1 {
		t.Fatalf("run calls = %d, want 1 (no attempt, no retry after the wait)", got)
	}
	close(fake.block)
	if runErr := <-held; runErr != nil {
		t.Fatalf("holder run: %v", runErr)
	}
}

// TestQueryRunner_CancelDuringWaitOpensNoSession pins the
// cancel discipline: canceling the caller's context while the
// leg waits for a slot returns the cancel at once, opens zero
// sessions for the canceled leg, and the waiting goroutine
// returns (no leak — the bounded join below is the evidence).
func TestQueryRunner_CancelDuringWaitOpensNoSession(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	holder, waiter := waitPair(t, fake)
	held := holdSlot(t, fake, holder)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := waiter.Run(ctx, "MATCH (n) RETURN n", nil)
		done <- err
	}()
	// Let the waiter park on the slot, prove it is still queued,
	// then cancel mid-wait.
	time.Sleep(40 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("waiter returned before cancel: %v, want it queued on the slot", err)
	default:
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel-during-wait error = %v, want a cancel", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled waiter never returned: goroutine leaked on the slot wait")
	}
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 (holder only): the canceled leg opens none", got)
	}
	close(fake.block)
	if runErr := <-held; runErr != nil {
		t.Fatalf("holder run: %v", runErr)
	}
}

// TestDelta_MixedTrafficFailsFastUnderImpactSaturation is the
// delta non-regression (Required proof 3): with the shared
// semaphore saturated by an impact statement and a second
// impact leg queued behind it, a delta statement still answers
// at once with its OverflowError (the retryable face, never a
// 500), latency far below the in-flight statement's hold, and
// the queued impact leg is still waiting when it does.
func TestDelta_MixedTrafficFailsFastUnderImpactSaturation(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 2)}
	src, err := NewSource(fake, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	src.query.retryDelay = time.Millisecond

	held := make(chan error, 1)
	go func() {
		_, runErr := src.QueryRunner().Run(context.Background(), "MATCH (n) RETURN n", nil)
		held <- runErr
	}()
	<-fake.entered

	queued := make(chan error, 1)
	go func() {
		_, runErr := src.QueryRunner().Run(context.Background(), "MATCH (n) RETURN n", nil)
		queued <- runErr
	}()
	time.Sleep(40 * time.Millisecond)
	select {
	case runErr := <-queued:
		t.Fatalf("impact leg returned during saturation: %v, want it queued", runErr)
	default:
	}

	start := time.Now()
	_, err = src.DeltaRunner().Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams)
	elapsed := time.Since(start)
	var overflow *OverflowError
	if !errors.As(err, &overflow) || overflow.Cap != 1 {
		t.Fatalf("delta under impact saturation = %v, want *OverflowError cap 1", err)
	}
	if !errors.Is(err, apilibadmin.ErrGraphUnavailable) {
		t.Fatalf("delta overflow = %v, want the apilib retryable sentinel (503), never a 500", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("delta overflow took %v: it must fail fast, never queue behind impact waiters", elapsed)
	}
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1: neither the queued leg nor the delta overflow reaches the driver", got)
	}
	select {
	case runErr := <-queued:
		t.Fatalf("impact leg returned while saturated: %v", runErr)
	default:
	}

	close(fake.block)
	if runErr := <-held; runErr != nil {
		t.Fatalf("saturating impact run: %v", runErr)
	}
	if runErr := <-queued; runErr != nil {
		t.Fatalf("queued impact run after release: %v", runErr)
	}
	if got := fake.sessionsOpened(); got != 2 {
		t.Fatalf("sessions opened = %d, want 2 after release (holder + queued leg served)", got)
	}
}
