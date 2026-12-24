// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"errors"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// TestRunner_TxTimeoutIsBoundedByReadTimeout pins that a far caller
// deadline cannot raise the transaction timeout past ReadTimeout.
func TestRunner_TxTimeoutIsBoundedByReadTimeout(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{}
	runner, _ := NewRunner(fake, testConfig(t))
	if _, err := runner.Run(deadlineCtx(t, time.Hour), AllowedStatement, okParams); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fake.timeouts[0]; got <= 0 || got > ReadTimeout {
		t.Fatalf("txTimeout = %v, want within (0, %v]", got, ReadTimeout)
	}
}

// TestRunner_ClientSideReadBudgetBoundsAHungRead pins that a hung read is
// cut at the runner's own budget, not the (far) caller deadline, and the
// slot comes back.
func TestRunner_ClientSideReadBudgetBoundsAHungRead(t *testing.T) {
	t.Parallel()

	cfg := testConfig(t)
	cfg.PoolSize, cfg.ConcurrencyCap = 1, 1
	fake := &fakeFactory{block: make(chan struct{}), ctxDoneErr: connectivityErr()}
	runner, _ := NewRunner(fake, cfg)
	runner.readTimeout = 50 * time.Millisecond
	_, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams)
	if !errors.Is(err, apilibadmin.ErrGraphReadDeadline) {
		t.Fatalf("Run = %v, want ErrGraphReadDeadline", err)
	}
	if fake.closed != 1 {
		t.Fatalf("sessions closed = %d, want 1", fake.closed)
	}
	close(fake.block)
	if _, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams); err != nil {
		t.Fatalf("Run after budget expiry = %v, want the slot free", err)
	}
}

// TestRunner_DeadlineDuringRetryWaitIsTheDeadlineVerdict pins that the
// retry pause honors the read context.
func TestRunner_DeadlineDuringRetryWaitIsTheDeadlineVerdict(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{runErr: unavailable()}
	runner, _ := NewRunner(fake, testConfig(t))
	runner.retryDelay = time.Minute
	_, err := runner.Run(deadlineCtx(t, 100*time.Millisecond), AllowedStatement, okParams)
	if !errors.Is(err, apilibadmin.ErrGraphReadDeadline) {
		t.Fatalf("Run = %v, want ErrGraphReadDeadline", err)
	}
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 (deadline hit during the wait)", got)
	}
}
