// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"errors"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

func unavailable() error {
	return &ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonTransient}
}

// TestRunner_RetriesUnavailableOnce pins the bounded retry: one fresh
// session per attempt, one span per Run, success on the second attempt.
func TestRunner_RetriesUnavailableOnce(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{
		rows:    []map[string]any{{"rel": "a.go"}},
		runErrs: []error{unavailable(), nil},
	}
	runner, _ := NewRunner(fake, testConfig(t))
	ctx, rec := withRecorder(deadlineCtx(t, time.Minute))
	rows, err := runner.Run(ctx, AllowedStatement, okParams)
	if err != nil || len(rows) != 1 {
		t.Fatalf("Run = (%v, %v), want one row", rows, err)
	}
	if fake.sessionsOpened() != 2 || fake.closed != 2 {
		t.Fatalf("opened=%d closed=%d, want 2/2 (fresh session per attempt)", fake.sessionsOpened(), fake.closed)
	}
	if n := len(rec.Snapshot()); n != 1 {
		t.Fatalf("spans = %d, want 1 per Run", n)
	}
}

// TestRunner_RetryIsBoundedAtTwoAttempts pins the attempt cap and that the
// slot is freed after an exhausted retry.
func TestRunner_RetryIsBoundedAtTwoAttempts(t *testing.T) {
	t.Parallel()

	cfg := testConfig(t)
	cfg.PoolSize, cfg.ConcurrencyCap = 1, 1
	fake := &fakeFactory{runErr: unavailable()}
	runner, _ := NewRunner(fake, cfg)
	_, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams)
	if !errors.Is(err, apilibadmin.ErrGraphUnavailable) {
		t.Fatalf("Run = %v, want ErrGraphUnavailable", err)
	}
	if got := fake.sessionsOpened(); got != 2 {
		t.Fatalf("sessions opened = %d, want exactly 2", got)
	}
	fake.mu.Lock()
	fake.runErr = nil
	fake.mu.Unlock()
	if _, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams); err != nil {
		t.Fatalf("Run after exhausted retry = %v, want the slot free", err)
	}
}

// TestRunner_NonRetryableVerdictsStopAfterOneSession pins that only
// unavailability retries.
func TestRunner_NonRetryableVerdictsStopAfterOneSession(t *testing.T) {
	t.Parallel()

	cases := map[string]error{
		"read failed": &ReadError{Sentinel: ErrGraphReadFailed, Reason: reasonServer},
		"deadline":    &ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: reasonDeadline},
		"unknown":     errors.New("boom"),
	}
	for name, runErr := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeFactory{runErr: runErr}
			runner, _ := NewRunner(fake, testConfig(t))
			if _, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams); err == nil {
				t.Fatal("Run = nil error")
			}
			if got := fake.sessionsOpened(); got != 1 {
				t.Fatalf("sessions opened = %d, want 1 (no retry)", got)
			}
		})
	}
}

// TestRunner_OverflowNeverOpensASession pins that the cap refusal is not
// a retried read.
func TestRunner_OverflowNeverRetries(t *testing.T) {
	t.Parallel()

	cfg := testConfig(t)
	cfg.PoolSize, cfg.ConcurrencyCap = 1, 1
	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	runner, _ := NewRunner(fake, cfg)
	done := make(chan error, 1)
	go func() {
		_, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams)
		done <- err
	}()
	<-fake.entered
	_, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams)
	var overflow *OverflowError
	if !errors.As(err, &overflow) {
		t.Fatalf("Run = %v, want OverflowError", err)
	}
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1", got)
	}
	close(fake.block)
	if err := <-done; err != nil {
		t.Fatalf("in-flight Run: %v", err)
	}
}
