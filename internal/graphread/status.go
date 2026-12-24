// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// StatusSpanName is the store span name emitted once per status
// statement that reaches the graph. It is fixed text: no statement,
// host, or credential.
const StatusSpanName = "graphread.status_graph_statement"

// StatusRunner is the coreserve GraphQuery for the status
// hosted-readiness and index-status handlers (status_statement.go
// carries the allowlist). It executes over the same Runner core as
// the delta-union lane — one session factory, slot set, read
// timeout, retry, and error classification — gated by the status
// allowlist instead of the single delta-union statement. It is
// safe for concurrent use.
type StatusRunner struct {
	runner *Runner
	// own reports whether Close releases the underlying driver: an
	// owning runner (OpenStatus, NewStatusRunner) does; one
	// derived from the delta-union Runner (Runner.StatusRunner)
	// does not, because that Runner's owner closes the shared pool.
	own bool
}

// Compile-time proof the adapter satisfies the library graph port.
var _ querycontract.GraphQuery = (*StatusRunner)(nil)

// NewStatusRunner builds an owning StatusRunner over sessions after
// validating cfg, the NewRunner shape for tests and OpenStatus.
func NewStatusRunner(sessions SessionFactory, cfg Config) (*StatusRunner, error) {
	runner, err := NewRunner(sessions, cfg)
	if err != nil {
		return nil, err
	}
	return &StatusRunner{runner: runner, own: true}, nil
}

// StatusRunner derives the status adapter over this Runner's pool:
// one driver, one slot set, one Bolt budget for both graph lanes.
// The derived runner's Close is a no-op (see own). A nil Runner
// derives nil.
func (r *Runner) StatusRunner() *StatusRunner {
	if r == nil {
		return nil
	}
	return &StatusRunner{runner: r}
}

// Close releases the underlying driver when this runner owns it. A
// nil or derived StatusRunner closes cleanly without touching the
// shared pool.
func (s *StatusRunner) Close(ctx context.Context) error {
	if s == nil || !s.own || s.runner == nil {
		return nil
	}
	return s.runner.Close(ctx)
}

// Run executes one allowlisted Run statement (the Detect pages and
// the by-state count).
func (s *StatusRunner) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	return s.run(ctx, cypher, params, false)
}

// RunSingle executes the allowlisted count statement and returns
// its first row, or nil with no error when the statement returns no
// rows — the core reader contract both handlers already judge.
func (s *StatusRunner) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := s.run(ctx, cypher, params, true)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// run is the Run/RunSingle core: the status allowlist check, the
// shared Runner execution, and the verdict bridge on failure. The
// library handlers pass the request context, which carries a
// deadline only because the dest seam bounds it; the core graph
// reader this adapter stands in for bounds every read itself, so
// a deadline-less context is bounded here with ReadTimeout
// rather than refused — an unbounded read still never runs, it
// is the adapter that supplies the bound.
func (s *StatusRunner) run(ctx context.Context, cypher string, params map[string]any, single bool) ([]map[string]any, error) {
	if s == nil || s.runner == nil {
		return nil, errors.New("graphread: status runner is not configured")
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, ReadTimeout)
		defer cancel()
	}
	rows, err := s.runner.runChecked(ctx, cypher, params, StatusSpanName, func() error {
		return checkStatusRequest(cypher, params, single)
	})
	if err != nil {
		return nil, statusBridgeVerdict(err)
	}
	return rows, nil
}

// statusVerdictError bridges one apilib verdict onto the library's
// identity-based claim. The coreserve handlers recognize graph
// verdicts with errors.Is against the parent module's internal
// querycontract sentinels, which no dest-importable package
// re-exports at this pin; the apilib sentinels the Runner
// classifies onto are distinct error values carrying the identical
// pinned texts. Without the bridge, a post-boot graph outage on
// the index route would answer the library's fixed 500 where core
// answers the retryable 503 (and a deadline the 500 where core
// answers 504). Is therefore also matches a target whose text is
// exactly the pinned verdict text this error carries — those two
// closed texts only — so the library claims the same verdict it
// claims for core's own reader, while dest-side errors.Is against
// the apilib sentinels keeps working through Unwrap.
type statusVerdictError struct {
	inner error
	text  string
}

// statusBridgeVerdict wraps an unavailable or deadline verdict in
// the bridge; every other error passes through untouched.
func statusBridgeVerdict(err error) error {
	switch {
	case errors.Is(err, apilibadmin.ErrGraphUnavailable):
		return &statusVerdictError{inner: err, text: apilibadmin.ErrGraphUnavailable.Error()}
	case errors.Is(err, apilibadmin.ErrGraphReadDeadline):
		return &statusVerdictError{inner: err, text: apilibadmin.ErrGraphReadDeadline.Error()}
	default:
		return err
	}
}

// Error renders the wrapped verdict only.
func (e *statusVerdictError) Error() string { return e.inner.Error() }

// Unwrap returns the classified verdict.
func (e *statusVerdictError) Unwrap() error { return e.inner }

// Is matches the wrapped chain and any distinct sentinel carrying
// the same pinned verdict text.
func (e *statusVerdictError) Is(target error) bool {
	return target != nil && target.Error() == e.text
}

// GraphReason delegates the closed reason label, when the wrapped
// verdict carries one, so log lines keep their accessor.
func (e *statusVerdictError) GraphReason() string {
	var read *ReadError
	if errors.As(e.inner, &read) {
		return read.GraphReason()
	}
	var overflow *OverflowError
	if errors.As(e.inner, &overflow) {
		return overflow.GraphReason()
	}
	return ""
}

// GraphStatusCode delegates the Neo.* status code, when present.
func (e *statusVerdictError) GraphStatusCode() string {
	var read *ReadError
	if errors.As(e.inner, &read) {
		return read.GraphStatusCode()
	}
	return ""
}
