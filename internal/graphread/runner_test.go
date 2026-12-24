// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

var okParams = map[string]any{AllowedParamKey: "repo-1"}

func deadlineCtx(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

// TestRunner_RunsAllowlistedStatement pins the success path: rows come
// back verbatim, the session closes, one neo4j read span is recorded, and
// the transaction timeout is bounded by the remaining deadline.
func TestRunner_RunsAllowlistedStatement(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{rows: []map[string]any{{"rel": "a.go", "entities": int64(2)}}}
	runner, err := NewRunner(fake, testConfig(t))
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	ctx, rec := withRecorder(deadlineCtx(t, 10*time.Second))

	rows, err := runner.Run(ctx, AllowedStatement, okParams)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rows) != 1 || rows[0]["rel"] != "a.go" || rows[0]["entities"] != int64(2) {
		t.Fatalf("rows = %v", rows)
	}
	if fake.sessionsOpened() != 1 || fake.runCalls() != 1 || fake.closed != 1 {
		t.Fatalf("opened=%d runs=%d closed=%d, want 1/1/1", fake.sessionsOpened(), fake.runCalls(), fake.closed)
	}
	if tx := fake.timeouts[0]; tx <= 0 || tx > ReadTimeout {
		t.Fatalf("txTimeout = %v, want within (0, ReadTimeout]", tx)
	}
	spans := rec.Snapshot()
	if len(spans) != 1 || spans[0].System != storespans.StoreSystemNeo4j ||
		spans[0].Operation != storespans.StoreOpRead || spans[0].Name != SpanName {
		t.Fatalf("spans = %+v, want one neo4j read span named %s", spans, SpanName)
	}
}

// TestRunner_RequiresContextDeadline pins control (b): no deadline, no
// driver contact.
func TestRunner_RequiresContextDeadline(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{}
	runner, _ := NewRunner(fake, testConfig(t))
	if _, err := runner.Run(context.Background(), AllowedStatement, okParams); !errors.Is(err, ErrDeadlineRequired) {
		t.Fatalf("Run without deadline = %v, want ErrDeadlineRequired", err)
	}
	if fake.sessionsOpened() != 0 {
		t.Fatal("driver reached without a deadline")
	}
}

// TestRunner_ExpiredContextIsTheDeadlineVerdict pins that an already
// expired context answers the timeout sentinel without driver contact,
// and a canceled one stays a cancel.
func TestRunner_ExpiredContextIsTheDeadlineVerdict(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{}
	runner, _ := NewRunner(fake, testConfig(t))
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := runner.Run(expired, AllowedStatement, okParams); !errors.Is(err, apilibadmin.ErrGraphReadDeadline) {
		t.Fatalf("Run(expired) = %v, want ErrGraphReadDeadline", err)
	}
	canceled, cancel2 := context.WithTimeout(context.Background(), time.Minute)
	cancel2()
	if _, err := runner.Run(canceled, AllowedStatement, okParams); !errors.Is(err, context.Canceled) ||
		errors.Is(err, apilibadmin.ErrGraphReadDeadline) {
		t.Fatalf("Run(canceled) = %v, want context.Canceled and not a deadline", err)
	}
	if fake.sessionsOpened() != 0 {
		t.Fatal("driver reached on a dead context")
	}
}

// TestRunner_ConcurrencyCapOverflowFailsFast pins control (d): with the
// cap exhausted the next call returns the typed overflow error at once,
// never reaching the driver, and a freed slot serves again.
func TestRunner_ConcurrencyCapOverflowFailsFast(t *testing.T) {
	t.Parallel()

	cfg := testConfig(t)
	cfg.PoolSize, cfg.ConcurrencyCap = 2, 2
	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 4)}
	runner, err := NewRunner(fake, cfg)
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams)
			done <- err
		}()
	}
	for i := 0; i < 2; i++ {
		<-fake.entered
	}

	ctx, rec := withRecorder(deadlineCtx(t, time.Minute))
	start := time.Now()
	_, err = runner.Run(ctx, AllowedStatement, okParams)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("overflow took %v, want a fast failure", elapsed)
	}
	var overflow *OverflowError
	if !errors.As(err, &overflow) || overflow.Cap != 2 {
		t.Fatalf("overflow err = %v, want *OverflowError cap 2", err)
	}
	if !errors.Is(err, apilibadmin.ErrGraphUnavailable) {
		t.Fatalf("overflow err = %v, want the apilib retryable sentinel", err)
	}
	if fake.sessionsOpened() != 2 {
		t.Fatalf("sessions = %d, want 2 (overflow never reaches the driver)", fake.sessionsOpened())
	}
	if n := len(rec.Snapshot()); n != 0 {
		t.Fatalf("overflow emitted %d spans, want 0", n)
	}

	close(fake.block)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatalf("in-flight Run: %v", err)
		}
	}
	if _, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams); err != nil {
		t.Fatalf("Run after release = %v, want success", err)
	}
}

// TestRunner_OverflowMapsToRetryable503 pins that the apilib handler
// turns the overflow into the retryable 503 with a Retry-After hint.
func TestRunner_OverflowMapsToRetryable503(t *testing.T) {
	t.Parallel()

	overflow := fmt.Errorf("read delta union graph for repo r: %w", &OverflowError{Cap: 4})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s", nil)
	if !apilibadmin.DeltaUnionGraphErrorHandler(rr, req, overflow) {
		t.Fatal("handler did not claim the overflow error")
	}
	if rr.Code != http.StatusServiceUnavailable || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("status=%d retry-after=%q, want retryable 503", rr.Code, rr.Header().Get("Retry-After"))
	}
	if strings.Contains(rr.Body.String(), "cap") {
		t.Fatalf("body leaks internals: %s", rr.Body.String())
	}
}

// TestRunner_ReleasesSlotOnFailure pins that a failing read frees its slot.
func TestRunner_ReleasesSlotOnFailure(t *testing.T) {
	t.Parallel()

	cfg := testConfig(t)
	cfg.PoolSize, cfg.ConcurrencyCap = 1, 1
	fake := &fakeFactory{runErr: errors.New("boom")}
	runner, _ := NewRunner(fake, cfg)
	for i := 0; i < 3; i++ {
		_, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams)
		var overflow *OverflowError
		if err == nil || errors.As(err, &overflow) {
			t.Fatalf("attempt %d err = %v, want a read failure not an overflow", i, err)
		}
	}
	if fake.closed != 3 {
		t.Fatalf("sessions closed = %d, want 3", fake.closed)
	}
}

// TestRunner_ErrorMapping pins the verdict mapping through the apilib
// classifier, and the scrub of unknown error text.
func TestRunner_ErrorMapping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		is   error
	}{
		{"deadline", context.DeadlineExceeded, apilibadmin.ErrGraphReadDeadline},
		{"already unavailable", fmt.Errorf("x: %w", apilibadmin.ErrGraphUnavailable), apilibadmin.ErrGraphUnavailable},
		{"already deadline", fmt.Errorf("x: %w", apilibadmin.ErrGraphReadDeadline), apilibadmin.ErrGraphReadDeadline},
		{"unknown", errors.New("dial tcp: auth " + testSecret), ErrGraphReadFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeFactory{runErr: tc.err}
			runner, _ := NewRunner(fake, testConfig(t))
			ctx, rec := withRecorder(deadlineCtx(t, time.Minute))
			_, err := runner.Run(ctx, AllowedStatement, okParams)
			if !errors.Is(err, tc.is) {
				t.Fatalf("Run err = %v, want errors.Is %v", err, tc.is)
			}
			if strings.Contains(err.Error(), testSecret) {
				t.Fatalf("error leaks secret text: %v", err)
			}
			if n := len(rec.Snapshot()); n != 1 {
				t.Fatalf("failing read emitted %d spans, want 1", n)
			}
		})
	}
}

// TestRunner_ClientCancelStaysCancel pins that a client cancel mid-read is
// reported as a cancel, not a verdict.
func TestRunner_ClientCancelStaysCancel(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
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
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrGraphReadFailed) {
		t.Fatalf("Run after cancel = %v, want context.Canceled", err)
	}
}

// TestNewRunner_RefusesBadInputs pins construction guards.
func TestNewRunner_RefusesBadInputs(t *testing.T) {
	t.Parallel()

	if _, err := NewRunner(nil, testConfig(t)); err == nil {
		t.Fatal("NewRunner(nil factory) = nil error")
	}
	bad := testConfig(t)
	bad.ConcurrencyCap = bad.PoolSize + 1
	if _, err := NewRunner(&fakeFactory{}, bad); err == nil {
		t.Fatal("NewRunner(cap != pool) = nil error")
	}
	var nilRunner *Runner
	if _, err := nilRunner.Run(deadlineCtx(t, time.Second), AllowedStatement, okParams); err == nil {
		t.Fatal("nil Runner.Run = nil error")
	}
	if err := nilRunner.Close(context.Background()); err != nil {
		t.Fatalf("nil Runner.Close = %v", err)
	}
}

// TestRunner_NilSessionFailsClosed pins a factory that yields no session.
func TestRunner_NilSessionFailsClosed(t *testing.T) {
	t.Parallel()

	runner, _ := NewRunner(&fakeFactory{nilSess: true}, testConfig(t))
	if _, err := runner.Run(deadlineCtx(t, time.Minute), AllowedStatement, okParams); !errors.Is(err, ErrGraphReadFailed) {
		t.Fatalf("Run with nil session = %v, want ErrGraphReadFailed", err)
	}
}

// TestRunner_CloseClosesFactory pins shutdown.
func TestRunner_CloseClosesFactory(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{closeFn: errors.New("close boom")}
	runner, _ := NewRunner(fake, testConfig(t))
	if err := runner.Close(context.Background()); err == nil {
		t.Fatal("Close did not surface the factory error")
	}
	if fake.closed != 1 {
		t.Fatalf("factory closed %d times, want 1", fake.closed)
	}
}
