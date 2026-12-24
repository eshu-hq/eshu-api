// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"fmt"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const (
	// SpanName is the store span name emitted once per call that reaches
	// the graph. It is fixed text: no statement, host, or credential.
	SpanName = "graphread.delta_union_graph_files"
	// ReadTimeout is the per-statement client-side read budget. It mirrors
	// core's DefaultGraphReadTimeout: every Run derives its own context
	// from the caller's with this bound, so a hung connection cannot pin a
	// slot until the (possibly much later) request deadline. The server
	// transaction timeout is whatever remains of this budget.
	ReadTimeout = 10 * time.Second
	// maxReadAttempts is the bounded retry for retryable unavailability:
	// the statement is a read, so a second attempt is idempotent. It
	// mirrors core's one-retry read policy.
	maxReadAttempts = 2
	// readRetryDelay is the pause between attempts.
	readRetryDelay = 25 * time.Millisecond
	// sessionCloseTimeout bounds session cleanup, which runs on a context
	// detached from the (possibly expired) read context.
	sessionCloseTimeout = 2 * time.Second
)

// Session is one read session: one statement, one bounded transaction.
// It is the seam the real driver glue (driver.go) implements, so
// everything else in the package is testable with a fake.
type Session interface {
	// Run executes cypher with params under a transaction timeout and
	// returns every row as a column-name map.
	Run(ctx context.Context, cypher string, params map[string]any, txTimeout time.Duration) ([]map[string]any, error)
	// Close releases the session's connection.
	Close(ctx context.Context) error
}

// SessionFactory opens read sessions. Implementations pin AccessModeRead
// and the configured database; the Runner never chooses either.
type SessionFactory interface {
	// NewReadSession opens one fresh session for one attempt.
	NewReadSession(ctx context.Context) Session
	// Close releases the underlying driver.
	Close(ctx context.Context) error
}

// Runner is the apilib DeltaUnionGraphRunner over a SessionFactory. It is
// safe for concurrent use.
type Runner struct {
	sessions SessionFactory
	slots    chan struct{}
	cap      int
	// readTimeout and retryDelay default to ReadTimeout and readRetryDelay;
	// they are fields so in-package tests can shorten them.
	readTimeout time.Duration
	retryDelay  time.Duration
}

// Compile-time proof the runner satisfies the apilib graph port.
var _ apilibadmin.DeltaUnionGraphRunner = (*Runner)(nil)

// NewRunner builds a Runner over sessions after validating cfg: the
// concurrency cap and pool size must satisfy the budget.
func NewRunner(sessions SessionFactory, cfg Config) (*Runner, error) {
	if sessions == nil {
		return nil, errors.New("graphread: session factory is required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return newRunnerWithSlots(sessions, cfg, make(chan struct{}, cfg.ConcurrencyCap)), nil
}

// newRunnerWithSlots builds a Runner on an existing slots semaphore.
// Source uses it so the delta Runner and the impact QueryRunner
// share one semaphore sized PoolSize == ConcurrencyCap (ruling
// Q1.7): two independent semaphores on one pool would queue on
// driver acquire and break the fleet ceiling in budget.go.
func newRunnerWithSlots(sessions SessionFactory, cfg Config, slots chan struct{}) *Runner {
	return &Runner{
		sessions: sessions,
		slots:    slots,
		cap:      cfg.ConcurrencyCap,

		readTimeout: ReadTimeout,
		retryDelay:  readRetryDelay,
	}
}

// Close releases the underlying driver. A nil Runner closes cleanly.
func (r *Runner) Close(ctx context.Context) error {
	if r == nil || r.sessions == nil {
		return nil
	}
	return r.sessions.Close(ctx)
}

// Run executes the allowlisted statement. Order matters and is the
// control surface: allowlist, deadline, concurrency slot, then the driver.
// A refused statement, a missing deadline, a dead context, or a full cap
// all return before any session is opened.
//
// Once a slot is held, the statement runs under a read context derived
// from ctx with the ReadTimeout bound. A retryable unavailability gets one
// more attempt on a fresh session inside the same slot and read context;
// deadline, cancel, and unclassified failures never retry.
func (r *Runner) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	return r.runChecked(ctx, cypher, params, SpanName, func() error { return checkRequest(cypher, params) })
}

// runChecked is the shared execution core behind Run and the status
// adapter (status.go): the caller's allowlist check runs first, then
// the deadline, slot, span, retry, and classification discipline is
// identical for both surfaces, so a second reviewed allowlist never
// forks the pool, cap, timeout, or error-mapping behavior.
func (r *Runner) runChecked(ctx context.Context, cypher string, params map[string]any, spanName string, check func() error) ([]map[string]any, error) {
	if r == nil || r.sessions == nil {
		return nil, errors.New("graphread: runner is not configured")
	}
	if err := check(); err != nil {
		return nil, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, ErrDeadlineRequired
	}
	if err := ctx.Err(); err != nil {
		return nil, r.classify(ctx, err)
	}
	if time.Until(deadline) <= 0 {
		return nil, r.classify(ctx, context.DeadlineExceeded)
	}

	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		return nil, &OverflowError{Cap: r.cap}
	}

	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemNeo4j,
		Operation: storespans.StoreOpRead,
		Name:      spanName,
	})
	readCtx, cancel := context.WithTimeout(ctx, r.readTimeout)
	defer cancel()

	var err error
	for attempt := 1; ; attempt++ {
		var rows []map[string]any
		rows, err = r.attempt(readCtx, cypher, params)
		if err == nil {
			return rows, nil
		}
		err = r.classify(readCtx, err)
		if attempt >= maxReadAttempts || !errors.Is(err, apilibadmin.ErrGraphUnavailable) {
			return nil, err
		}
		timer := time.NewTimer(r.retryDelay)
		select {
		case <-readCtx.Done():
			timer.Stop()
			return nil, r.classify(readCtx, readCtx.Err())
		case <-timer.C:
		}
	}
}

// attempt runs the statement once on a fresh read session.
func (r *Runner) attempt(readCtx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	session := r.sessions.NewReadSession(readCtx)
	if session == nil {
		return nil, &ReadError{Sentinel: ErrGraphReadFailed, Reason: reasonNoSession}
	}
	defer func() {
		// Cleanup must outlive a canceled or expired read context. A close
		// failure cannot change the already-decided verdict.
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(readCtx), sessionCloseTimeout)
		defer cancel()
		_ = session.Close(closeCtx)
	}()
	txTimeout := r.readTimeout
	if deadline, ok := readCtx.Deadline(); ok {
		txTimeout = time.Until(deadline)
	}
	if txTimeout <= 0 {
		return nil, context.DeadlineExceeded
	}
	return session.Run(readCtx, cypher, params, txTimeout)
}

// verdictSentinels are the apilib graph-verdict sentinels a read failure
// may already carry, paired with the closed reason label each reports.
var verdictSentinels = []struct {
	sentinel error
	reason   string
}{
	{apilibadmin.ErrGraphReadDeadline, reasonDeadline},
	{apilibadmin.ErrGraphUnavailable, reasonTransient},
	{apilibadmin.ErrReaderRetryable, reasonTransient},
	{apilibadmin.ErrSnapshotExportRefused, reasonServer},
}

// classify maps a read failure onto the apilib verdicts. The read context
// is consulted first, as core does: the driver's ConnectivityError does not
// unwrap to the context error, so a blocked read released by its deadline
// would otherwise surface as a retryable 503 where core answers 504. An
// expired read context is the deadline verdict (keeping a server Neo.*
// code when the failure carried one); a canceled one stays a cancel. Only
// then does apilib's own classifier run; its result is rebuilt as a
// text-free ReadError so no session implementation can leak error text into
// the response path. Anything unrecognized becomes ErrGraphReadFailed.
func (r *Runner) classify(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		var inner *ReadError
		code := ""
		if errors.As(err, &inner) {
			code = inner.Code
		}
		return &ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: reasonDeadline, Code: code}
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("graphread: read canceled: %w", context.Canceled)
	}
	classified := apilibadmin.ClassifyDeltaUnionGraphReadError(ctx, err)
	var read *ReadError
	if errors.As(classified, &read) {
		return read
	}
	for _, v := range verdictSentinels {
		if errors.Is(classified, v.sentinel) {
			return &ReadError{Sentinel: v.sentinel, Reason: v.reason}
		}
	}
	return &ReadError{Sentinel: ErrGraphReadFailed, Reason: reasonUnclassified}
}
