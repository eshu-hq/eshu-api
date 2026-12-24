// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// connectivityErr is what the real driver returns when a blocked read is
// released by its context: a ConnectivityError that does not unwrap to the
// context error.
func connectivityErr() error {
	return &ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonConnectivity}
}

// TestRunner_ReadDeadlineBeatsConnectivity pins that the read context is
// consulted first: a driver connectivity failure that coincides with an
// expired read deadline is the 504 deadline verdict, as in core, never the
// retryable 503.
func TestRunner_ReadDeadlineBeatsConnectivity(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), ctxDoneErr: connectivityErr()}
	runner, _ := NewRunner(fake, testConfig(t))
	_, err := runner.Run(deadlineCtx(t, 100*time.Millisecond), AllowedStatement, okParams)
	if !errors.Is(err, apilibadmin.ErrGraphReadDeadline) {
		t.Fatalf("Run = %v, want ErrGraphReadDeadline", err)
	}
	if errors.Is(err, apilibadmin.ErrGraphUnavailable) {
		t.Fatalf("Run = %v, must not be ErrGraphUnavailable", err)
	}
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 (a deadline is never retried)", got)
	}
}

// TestRunner_ReadDeadlineKeepsServerCode pins that the Neo.* code on an
// inner ReadError survives the deadline reclassification.
func TestRunner_ReadDeadlineKeepsServerCode(t *testing.T) {
	t.Parallel()

	inner := &ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonTransient, Code: "Neo.TransientError.X"}
	fake := &fakeFactory{block: make(chan struct{}), ctxDoneErr: inner}
	runner, _ := NewRunner(fake, testConfig(t))
	_, err := runner.Run(deadlineCtx(t, 100*time.Millisecond), AllowedStatement, okParams)
	var re *ReadError
	if !errors.As(err, &re) || re.Code != "Neo.TransientError.X" || re.Reason != reasonDeadline {
		t.Fatalf("Run = %#v, want deadline ReadError keeping the server code", err)
	}
}

// TestRunner_ClientCancelBeatsConnectivity pins that a client cancel is a
// cancel even when the driver reports it as a connectivity failure.
func TestRunner_ClientCancelBeatsConnectivity(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1), ctxDoneErr: connectivityErr()}
	runner, _ := NewRunner(fake, testConfig(t))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx, AllowedStatement, okParams)
		errc <- err
	}()
	<-fake.entered
	cancel()
	err := <-errc
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	if errors.Is(err, apilibadmin.ErrGraphUnavailable) || errors.Is(err, apilibadmin.ErrGraphReadDeadline) {
		t.Fatalf("Run = %v, must be neither unavailable nor deadline", err)
	}
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 (a cancel is never retried)", got)
	}
}
