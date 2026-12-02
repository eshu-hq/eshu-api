// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// coreUnavailableTextSentinel stands in for the parent module's
// internal querycontract.ErrGraphUnavailable: a distinct error value
// carrying the same pinned text. The bridge must make the library's
// errors.Is claim it.
var coreUnavailableTextSentinel = errors.New("graph temporarily unavailable; retry after graph health is restored")

// coreDeadlineTextSentinel stands in for querycontract.ErrGraphReadDeadline.
var coreDeadlineTextSentinel = errors.New("graph query exceeded its deadline")

func newStatusTestRunner(t *testing.T, fake *fakeFactory) *StatusRunner {
	t.Helper()
	runner, err := NewStatusRunner(fake, testConfig(t))
	if err != nil {
		t.Fatalf("NewStatusRunner: %v", err)
	}
	return runner
}

func statusDeadlineCtx(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), time.Minute)
}

// TestStatusRunnerRunSingleSemantics pins the core reader contract:
// first row, or nil with no error when the statement returns no rows.
func TestStatusRunnerRunSingleSemantics(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{rows: []map[string]any{{"count": int64(7)}, {"count": int64(9)}}}
	runner := newStatusTestRunner(t, fake)
	ctx, cancel := statusDeadlineCtx(t)
	defer cancel()

	row, err := runner.RunSingle(ctx, StatusRepositoryCountCypher, nil)
	if err != nil || row["count"] != int64(7) {
		t.Fatalf("RunSingle = (%v, %v), want first row", row, err)
	}
	rows, err := runner.Run(ctx, statusCountByStateCypher, nil)
	if err != nil || len(rows) != 2 {
		t.Fatalf("Run = (%v, %v), want both rows", rows, err)
	}

	fake.rows = nil
	row, err = runner.RunSingle(ctx, StatusRepositoryCountCypher, nil)
	if err != nil || row != nil {
		t.Fatalf("RunSingle over no rows = (%v, %v), want (nil, nil)", row, err)
	}

	// A deadline-less context (the library's raw request context
	// on a standalone mux) is bounded by the adapter itself, like
	// the core reader: the statement runs under a transaction
	// timeout no larger than ReadTimeout.
	fake.rows = []map[string]any{{"count": int64(4)}}
	before := fake.runCalls()
	row, err = runner.RunSingle(context.Background(), StatusRepositoryCountCypher, nil)
	if err != nil || row["count"] != int64(4) {
		t.Fatalf("deadline-less RunSingle = (%v, %v), want the bounded read", row, err)
	}
	fake.mu.Lock()
	timeout := fake.timeouts[len(fake.timeouts)-1]
	fake.mu.Unlock()
	if fake.runCalls() != before+1 || timeout <= 0 || timeout > ReadTimeout {
		t.Fatalf("deadline-less read tx timeout = %s, want within %s", timeout, ReadTimeout)
	}
}

// TestStatusRunnerRefusesBeforeTheDriver: refused statements, params,
// and methods never reach the session factory and emit no span.
func TestStatusRunnerRefusesBeforeTheDriver(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{}
	runner := newStatusTestRunner(t, fake)
	ctx, cancel := statusDeadlineCtx(t)
	defer cancel()
	ctx, rec := withRecorder(ctx)

	if _, err := runner.Run(ctx, refusedStatusStatements[0], map[string]any{"allowed_repository_ids": []string{"r"}}); !errors.Is(err, ErrStatusStatementNotAllowed) {
		t.Fatalf("scoped count = %v, want ErrStatusStatementNotAllowed", err)
	}
	if _, err := runner.Run(ctx, StatusRepositoryCountCypher, nil); !errors.Is(err, ErrStatusStatementNotAllowed) {
		t.Fatalf("count via Run = %v, want ErrStatusStatementNotAllowed", err)
	}
	if _, err := runner.RunSingle(ctx, statusCountByStateCypher, nil); !errors.Is(err, ErrStatusStatementNotAllowed) {
		t.Fatalf("by-state via RunSingle = %v, want ErrStatusStatementNotAllowed", err)
	}
	if _, err := runner.Run(ctx, statusInstanceEdgeCypher, map[string]any{"ids": []string{}}); !errors.Is(err, ErrStatusParamsNotAllowed) {
		t.Fatalf("empty ids = %v, want ErrStatusParamsNotAllowed", err)
	}
	if fake.sessionsOpened() != 0 || fake.runCalls() != 0 {
		t.Fatalf("driver reached: sessions=%d runs=%d, want zero", fake.sessionsOpened(), fake.runCalls())
	}
	if n := len(rec.Snapshot()); n != 0 {
		t.Fatalf("refused calls emitted %d spans, want 0", n)
	}
	// The delta-union statement is not widened by the status surface,
	// and the status statements are not accepted by the delta runner.
	if _, err := runner.Run(ctx, AllowedStatement, map[string]any{AllowedParamKey: "r"}); !errors.Is(err, ErrStatusStatementNotAllowed) {
		t.Fatalf("delta statement on status runner = %v, want ErrStatusStatementNotAllowed", err)
	}
	delta, err := NewRunner(&fakeFactory{}, testConfig(t))
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	if _, err := delta.Run(ctx, StatusRepositoryCountCypher, nil); !errors.Is(err, ErrStatementNotAllowed) {
		t.Fatalf("status statement on delta runner = %v, want ErrStatementNotAllowed", err)
	}
}

// TestStatusVerdictBridge: an unavailable verdict from the driver is
// claimed both by the apilib sentinel (dest-side handlers) and by a
// distinct sentinel carrying the pinned core text (the library's
// WriteGraphReadError), while an unclassified failure is claimed by
// neither core verdict.
func TestStatusVerdictBridge(t *testing.T) {
	t.Parallel()

	ctx, cancel := statusDeadlineCtx(t)
	defer cancel()

	unavailable := &fakeFactory{runErr: &ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonConnectivity}}
	_, err := newStatusTestRunner(t, unavailable).Run(ctx, statusCountByStateCypher, nil)
	if err == nil {
		t.Fatal("unavailable Run returned nil error")
	}
	if !errors.Is(err, apilibadmin.ErrGraphUnavailable) {
		t.Errorf("errors.Is(err, apilib unavailable) = false: %v", err)
	}
	if !errors.Is(err, coreUnavailableTextSentinel) {
		t.Errorf("errors.Is(err, core-text unavailable) = false: the library would answer 500, not 503: %v", err)
	}
	if errors.Is(err, coreDeadlineTextSentinel) {
		t.Errorf("unavailable verdict also matches the deadline text: %v", err)
	}

	unclassified := &fakeFactory{runErr: errors.New("boom with host detail")}
	_, err = newStatusTestRunner(t, unclassified).Run(ctx, statusCountByStateCypher, nil)
	if err == nil {
		t.Fatal("unclassified Run returned nil error")
	}
	if errors.Is(err, coreUnavailableTextSentinel) || errors.Is(err, coreDeadlineTextSentinel) {
		t.Errorf("unclassified failure claimed by a core verdict: %v", err)
	}
	if !errors.Is(err, ErrGraphReadFailed) {
		t.Errorf("unclassified failure = %v, want ErrGraphReadFailed face", err)
	}
}

// TestStatusVerdictBridgeDeadline: the deadline verdict bridges
// the same way, and the wrapped error keeps the closed reason/code
// accessors the log line reads.
func TestStatusVerdictBridgeDeadlineAndAccessors(t *testing.T) {
	t.Parallel()

	ctx, cancel := statusDeadlineCtx(t)
	defer cancel()

	deadline := &fakeFactory{runErr: &ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: reasonDeadline, Code: "Neo.ClientError.Transaction.TransactionTimedOut"}}
	_, err := newStatusTestRunner(t, deadline).Run(ctx, statusCountByStateCypher, nil)
	if err == nil {
		t.Fatal("deadline Run returned nil error")
	}
	if !errors.Is(err, apilibadmin.ErrGraphReadDeadline) || !errors.Is(err, coreDeadlineTextSentinel) {
		t.Errorf("deadline bridge misses a sentinel side: %v", err)
	}
	if errors.Is(err, coreUnavailableTextSentinel) {
		t.Errorf("deadline verdict also matches the unavailable text: %v", err)
	}
	if err.Error() == "" || !strings.Contains(err.Error(), "graph query exceeded its deadline") {
		t.Errorf("bridged Error() = %q, want the wrapped verdict text only", err.Error())
	}
	reasoned, ok := err.(interface {
		GraphReason() string
		GraphStatusCode() string
	})
	if !ok || reasoned.GraphReason() != reasonDeadline || reasoned.GraphStatusCode() != "Neo.ClientError.Transaction.TransactionTimedOut" {
		t.Errorf("bridged accessors = %v (ok %v), want deadline reason and the Neo.* code", reasoned, ok)
	}

	overflow := &statusVerdictError{inner: &OverflowError{Cap: 4}, text: apilibadmin.ErrGraphUnavailable.Error()}
	if overflow.GraphReason() != reasonOverflow || overflow.GraphStatusCode() != "" {
		t.Errorf("overflow accessors = (%q, %q), want overflow/empty", overflow.GraphReason(), overflow.GraphStatusCode())
	}
	plain := &statusVerdictError{inner: errors.New("plain"), text: "x"}
	if plain.GraphReason() != "" || plain.GraphStatusCode() != "" {
		t.Errorf("plain accessors = (%q, %q), want empty", plain.GraphReason(), plain.GraphStatusCode())
	}
	if _, err := NewStatusRunner(nil, testConfig(t)); err == nil {
		t.Error("NewStatusRunner with no sessions returned nil error")
	}
	if _, err := OpenStatus(Config{}); err == nil {
		t.Error("OpenStatus with invalid config returned nil error")
	}
	if statusParamOK(statusParamKind(99), "x") {
		t.Error("unknown param kind accepted")
	}
	if err := checkStatusRequest(statusCandidatePageCypher, map[string]any{"after": "", "limit": int32(7)}, false); err != nil {
		t.Errorf("int32 limit refused: %v", err)
	}
}

// TestStatusRunnerSharesDeltaPool: a StatusRunner derived from the
// delta-union Runner serves through the same session factory and does
// not close it; an owning StatusRunner closes its own.
func TestStatusRunnerSharesDeltaPool(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{rows: []map[string]any{{"count": int64(1)}}}
	delta, err := NewRunner(fake, testConfig(t))
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	derived := delta.StatusRunner()
	if derived == nil {
		t.Fatal("Runner.StatusRunner() = nil")
	}
	ctx, cancel := statusDeadlineCtx(t)
	defer cancel()
	if _, err := derived.RunSingle(ctx, StatusRepositoryCountCypher, nil); err != nil {
		t.Fatalf("derived RunSingle: %v", err)
	}
	if fake.runCalls() != 1 {
		t.Fatalf("derived runner used the shared factory %d times, want 1", fake.runCalls())
	}
	if err := derived.Close(ctx); err != nil {
		t.Fatalf("derived Close: %v", err)
	}
	fake.mu.Lock()
	closed := fake.closed
	fake.mu.Unlock()
	if closed != 1 { // the one session close, never a factory close yet
		t.Fatalf("factory closes after derived Close = %d, want just the session close (1)", closed)
	}
	if err := delta.Close(ctx); err != nil {
		t.Fatalf("delta Close: %v", err)
	}

	ownFake := &fakeFactory{}
	own := newStatusTestRunner(t, ownFake)
	if err := own.Close(ctx); err != nil {
		t.Fatalf("owning Close: %v", err)
	}
	ownFake.mu.Lock()
	ownClosed := ownFake.closed
	ownFake.mu.Unlock()
	if ownClosed != 1 {
		t.Fatalf("owning Close closed factory %d times, want 1", ownClosed)
	}

	var nilRunner *StatusRunner
	if err := nilRunner.Close(ctx); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
	if _, err := nilRunner.Run(ctx, statusCountByStateCypher, nil); err == nil {
		t.Fatal("nil StatusRunner Run returned nil error")
	}
	if (*Runner)(nil).StatusRunner() != nil {
		t.Fatal("nil Runner.StatusRunner() != nil")
	}
}
