// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// QueryRunner is the general coreserve.GraphQuery adapter for the
// impact read family (arbiter ruling Q1 on the impact L1 adapter).
// It runs library-controlled statement templates — never
// caller-authored Cypher — over the existing SessionFactory seam,
// behind the production write-token scanner (cypher_scan.go): every
// statement is scanned before any session opens and an empty or
// write-capable statement is refused with zero driver contact.
//
// Three deliberate divergences from the delta Runner (ruling
// Q1.5; the third is the #424 bounded-wait ruling (c), which
// supersedes the L1 "fail-fast, never queue" admission for this
// runner only): QueryRunner does not require a caller deadline
// (it derives its own 10 s bound per statement, as core's reader
// does; the impact seam supplies the whole-request budget); its
// failures carry the bridged core sentinel face (CoreGraphError),
// not the apilib delta verdicts, because the pinned impact
// handlers decide 503/504 by errors.Is against core's
// querycontract sentinels, which the pinned coreserve does not
// export; and slot acquisition is a bounded wait inside that
// same 10 s budget, not fail-fast — the read context is derived
// before the wait, so waiting consumes the statement budget
// exactly as core derives its read context before any session
// acquire, and a leg that out-waits its budget answers the
// bridged deadline face before any session opens (nothing ever
// queues on the driver; waiters are statements, four still run
// concurrently). Execution policy otherwise mirrors core and
// the delta runner, which already agree: 10 s per statement,
// 2 attempts with a 25 ms pause on unavailability only.

// ImpactSpanName is the store span name emitted once per driver
// statement attempt on the impact lane (one per attempt, retry
// included; ruling Q1.5). It is fixed text: no statement, host,
// or credential.
const ImpactSpanName = "graphread.impact_graph_query"

// FindingsSpanName is the store span name of the findings lane's
// graph leg (the secrets/IAM posture-summary grant section,
// eshu-hq/eshu-api#271), recorded by the runner WithSpanName derives
// for that lane. Fixed text, like ImpactSpanName.
const FindingsSpanName = "graphread.findings_graph_query"

// Core public graph-read texts (pin querycontract/graphreaderr.go).
// They are the only strings CoreGraphError ever renders: wrapped
// handler chains can reach the client with Error(), so the reason
// and Neo.* code ride the GraphReason/GraphStatusCode accessors
// instead, never the Error() string.
const (
	coreTextUnavailable = "graph temporarily unavailable; retry after graph health is restored"
	coreTextDeadline    = "graph query exceeded its deadline"
	coreTextFailed      = "graph query failed"
)

// CoreGraphError is the bridged core sentinel face. Core's impact
// handlers classify by errors.Is(err, querycontract.ErrGraphUnavailable
// / ErrGraphReadDeadline); the pinned coreserve exports no such
// sentinel and dest's apilib sentinels are distinct errors.New
// values despite identical text (pin neo4j_read_policy.go
// documents exactly this identity trap), so reusing the delta
// classification unchanged would silently turn core's 503/504 into
// 500s. CoreGraphError bridges by text: Error() renders precisely
// the core public text and Is matches a target carrying the same
// text for the two classified verdicts. The failed face matches
// nothing: handlers fall through to their fixed 500 for it.
//
// DEFER: a coreserve pin exporting ErrGraphUnavailable /
// ErrGraphReadDeadline / ErrGraphQueryFailed aliases retires this
// bridge, at the next coreserve bump made for another reason (no bump
// for this alone). For the impact lane it is still required before
// any flag-ON live claim (L8). For the findings lane (secrets/IAM
// posture-summary) and the IaC resources lane it gates no live claim
// (arbiter ruling recorded in
// docs/decisions/secrets-iam-graph-errors.md): the bridge is accepted
// there, and the drift guard is the 503/504/500 status-class suite
// through the real pinned handler and this runner
// (api/secretsiam_summary_parity_test.go), which must run on every
// coreserve pin bump.
type CoreGraphError struct {
	text string
	// Reason is one of the closed reason labels.
	Reason string
	// Code is the Neo.* status code, empty when the failure was not
	// a server response.
	Code string
}

// Error renders exactly the core public text, nothing else.
func (e *CoreGraphError) Error() string { return e.text }

// Is reports whether target is the core sentinel this error
// bridges, judged by exact text equality for the two classified
// verdicts (unavailable, deadline). The failed face never matches.
func (e *CoreGraphError) Is(target error) bool {
	if target == nil {
		return false
	}
	if e.text != coreTextUnavailable && e.text != coreTextDeadline {
		return false
	}
	return target.Error() == e.text
}

// GraphReason returns the closed reason label.
func (e *CoreGraphError) GraphReason() string { return e.Reason }

// GraphStatusCode returns the Neo.* status code, empty when none.
func (e *CoreGraphError) GraphStatusCode() string { return e.Code }

// isCoreUnavailable reports whether err is the bridged unavailable
// verdict (the only retryable one).
func isCoreUnavailable(err error) bool {
	var coreErr *CoreGraphError
	return errors.As(err, &coreErr) && coreErr.text == coreTextUnavailable
}

// QueryRunner implements coreserve.GraphQuery over a
// SessionFactory. It is safe for concurrent use.
type QueryRunner struct {
	sessions SessionFactory
	slots    chan struct{}
	cap      int
	// readTimeout and retryDelay default to ReadTimeout and
	// readRetryDelay; they are fields so in-package tests can
	// shorten them.
	readTimeout time.Duration
	retryDelay  time.Duration
	// spanName is the store span name; empty is ImpactSpanName, so
	// every runner built before per-lane names keeps its span.
	spanName string
}

// WithSpanName returns a runner that records name as its store span
// name and shares everything else with q: the same sessions, the same
// slots semaphore, the same statement policy. Slot sharing is the
// point: a lane that derives its runner here contends with the impact
// lane (and every other QueryRunner consumer) for the one per-replica
// cap, so the fleet ceiling in budget.go is unchanged and only the
// span name tells the lanes apart. An empty name keeps
// ImpactSpanName; a nil q returns nil. q itself is not modified.
func (q *QueryRunner) WithSpanName(name string) *QueryRunner {
	if q == nil {
		return nil
	}
	derived := *q
	derived.spanName = name
	return &derived
}

// storeSpanName is the span name this runner records.
func (q *QueryRunner) storeSpanName() string {
	if q.spanName == "" {
		return ImpactSpanName
	}
	return q.spanName
}

// QueryRunner structurally satisfies the coreserve GraphQuery
// port (Run + RunSingle). The compile-time proof lives in
// cmd/eshu-api/impact_boot.go, beside the only production wiring:
// importing coreserve here would drag the full library (and its
// cgo tree-sitter chain) into every graphread test binary,
// including the live-neo4j lane, which this package must stay
// light enough to run anywhere the delta runner runs.

// NewQueryRunner builds a QueryRunner over sessions after
// validating cfg, with its own slots semaphore. Production boot
// uses OpenSource so both runners share one semaphore; this
// constructor is the test seam.
func NewQueryRunner(sessions SessionFactory, cfg Config) (*QueryRunner, error) {
	if sessions == nil {
		return nil, errors.New("graphread: session factory is required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return newQueryRunnerWithSlots(sessions, cfg, make(chan struct{}, cfg.ConcurrencyCap)), nil
}

// newQueryRunnerWithSlots builds a QueryRunner on an existing
// slots semaphore (see newRunnerWithSlots).
func newQueryRunnerWithSlots(sessions SessionFactory, cfg Config, slots chan struct{}) *QueryRunner {
	return &QueryRunner{
		sessions:    sessions,
		slots:       slots,
		cap:         cfg.ConcurrencyCap,
		readTimeout: ReadTimeout,
		retryDelay:  readRetryDelay,
	}
}

// Run executes one scanned read statement. Order matters and is
// the control surface: scanner, context state, read context,
// concurrency slot, then the driver — a refused statement or a
// dead context returns before any wait, and a leg that out-waits
// its budget returns the bridged deadline face, all before any
// session is opened. Unlike the delta Runner it derives its own
// 10 s bound, so a caller context without a deadline is served,
// never refused; the bound is derived before slot acquisition
// so the bounded wait consumes the statement budget (ruling
// (c) decision 1). A retryable unavailability gets one more
// attempt on a fresh session inside the same slot and read
// context; deadline, cancel, and failed reads never retry.
// Driver values pass through untouched: handlers and the path
// probe type-switch on driver node values.
func (q *QueryRunner) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	if q == nil || q.sessions == nil {
		return nil, errors.New("graphread: query runner is not configured")
	}
	if err := checkImpactStatement(cypher); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, q.classifyCore(ctx, err)
	}

	readCtx, cancel := context.WithTimeout(ctx, q.readTimeout)
	defer cancel()

	select {
	case q.slots <- struct{}{}:
		defer func() { <-q.slots }()
	case <-readCtx.Done():
		return nil, q.classifyCore(readCtx, readCtx.Err())
	}

	var err error
	for attempt := 1; ; attempt++ {
		var rows []map[string]any
		rows, err = q.attempt(readCtx, cypher, params)
		if err == nil {
			return rows, nil
		}
		err = q.classifyCore(readCtx, err)
		if attempt >= maxReadAttempts || !isCoreUnavailable(err) {
			return nil, err
		}
		timer := time.NewTimer(q.retryDelay)
		select {
		case <-readCtx.Done():
			timer.Stop()
			return nil, q.classifyCore(readCtx, readCtx.Err())
		case <-timer.C:
		}
	}
}

// RunSingle executes one statement expecting at most one row,
// exactly core's semantics (pin neo4j.go RunSingle): nil, nil on
// zero rows, else the first row, values untouched.
func (q *QueryRunner) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := q.Run(ctx, cypher, params)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}

// checkImpactStatement runs the production write-token scanner.
// An empty statement is refused outright; any finding refuses
// with the bridged failed face (the handlers' fixed 500), so a
// scanner refusal can never masquerade as a retryable outage.
func checkImpactStatement(cypher string) error {
	if strings.TrimSpace(cypher) == "" {
		return &CoreGraphError{text: coreTextFailed, Reason: reasonRefused}
	}
	if len(cypherWriteFindings(cypher)) != 0 {
		return &CoreGraphError{text: coreTextFailed, Reason: reasonRefused}
	}
	return nil
}

// attempt runs the statement once on a fresh read session,
// recording the store span here so it lands once per driver
// statement, retry attempts included (ruling Q1.5) — and
// only once the driver is actually about to be asked.
func (q *QueryRunner) attempt(readCtx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	session := q.sessions.NewReadSession(readCtx)
	if session == nil {
		return nil, &CoreGraphError{text: coreTextFailed, Reason: reasonNoSession}
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(readCtx), sessionCloseTimeout)
		defer cancel()
		_ = session.Close(closeCtx)
	}()
	txTimeout := q.readTimeout
	if deadline, ok := readCtx.Deadline(); ok {
		txTimeout = time.Until(deadline)
	}
	if txTimeout <= 0 {
		return nil, context.DeadlineExceeded
	}
	storespans.RecordStoreSpan(readCtx, storespans.StoreSpan{
		System:    storespans.StoreSystemNeo4j,
		Operation: storespans.StoreOpRead,
		Name:      q.storeSpanName(),
	})
	return session.Run(readCtx, cypher, params, txTimeout)
}

// classifyCore maps a read failure onto the bridged core face.
// The session layer already classified driver failures into a
// neutral ReadError (sentinel + closed reason + Neo.* code, see
// mapDriverError); the delta Runner keeps mapping those to the
// apilib verdicts while this runner re-faces the same verdict
// for core's handlers. The read context is consulted first, as
// core does: an expired read context is the deadline verdict
// (keeping a server Neo.* code when the failure carried one); a
// canceled one stays a cancel. Anything unrecognized becomes the
// failed face. Driver text never survives: only the bridged
// text, reason, and code do.
func (q *QueryRunner) classifyCore(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		var inner *ReadError
		code := ""
		if errors.As(err, &inner) {
			code = inner.Code
		}
		return &CoreGraphError{text: coreTextDeadline, Reason: reasonDeadline, Code: code}
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("graphread: read canceled: %w", context.Canceled)
	}
	var bridged *CoreGraphError
	if errors.As(err, &bridged) {
		return bridged
	}
	var read *ReadError
	reason, code := reasonUnclassified, ""
	if errors.As(err, &read) {
		reason, code = read.Reason, read.Code
	}
	switch {
	case errors.Is(err, apilibadmin.ErrGraphReadDeadline), errors.Is(err, context.DeadlineExceeded):
		return &CoreGraphError{text: coreTextDeadline, Reason: reasonDeadline, Code: code}
	case errors.Is(err, apilibadmin.ErrGraphUnavailable), errors.Is(err, apilibadmin.ErrReaderRetryable):
		if reason == reasonUnclassified {
			reason = reasonTransient
		}
		return &CoreGraphError{text: coreTextUnavailable, Reason: reason, Code: code}
	default:
		return &CoreGraphError{text: coreTextFailed, Reason: reason, Code: code}
	}
}

// Source is the one shared graph-read source (ruling Q1.7): one
// driver factory, one slots semaphore sized
// PoolSize == ConcurrencyCap, both runners on top. The boot opens
// it once (first ON lane wins) and registers one graph_read
// closer, so the fleet ceiling in budget.go
// (4 x (1+1) = 8) is unchanged by the second runner.
type Source struct {
	factory SessionFactory
	cfg     Config
	delta   *Runner
	query   *QueryRunner
}

// OpenSource builds a Source over a dedicated read-only driver.
// The driver dials lazily, so OpenSource does not contact the
// server.
func OpenSource(cfg Config) (*Source, error) {
	factory, err := newDriverFactory(cfg)
	if err != nil {
		return nil, err
	}
	return NewSource(factory, cfg)
}

// NewSource builds a Source over an existing SessionFactory (the
// test seam; production uses OpenSource).
func NewSource(sessions SessionFactory, cfg Config) (*Source, error) {
	if sessions == nil {
		return nil, errors.New("graphread: session factory is required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	slots := make(chan struct{}, cfg.ConcurrencyCap)
	return &Source{
		factory: sessions,
		cfg:     cfg,
		delta:   newRunnerWithSlots(sessions, cfg, slots),
		query:   newQueryRunnerWithSlots(sessions, cfg, slots),
	}, nil
}

// DeltaRunner returns the delta-union Runner on the shared pool.
func (s *Source) DeltaRunner() *Runner { return s.delta }

// QueryRunner returns the impact QueryRunner on the shared pool.
func (s *Source) QueryRunner() *QueryRunner { return s.query }

// Config returns the validated configuration the source opened
// with (the boot reads ConcurrencyCap for its admission
// arithmetic).
func (s *Source) Config() Config { return s.cfg }

// Close releases the underlying driver exactly once per call; the
// boot registers it as the single graph_read closer. A nil Source
// closes cleanly. Neither runner's Close may be used for a
// Source-owned factory: it would close the shared driver under
// the sibling runner.
func (s *Source) Close(ctx context.Context) error {
	if s == nil || s.factory == nil {
		return nil
	}
	return s.factory.Close(ctx)
}
