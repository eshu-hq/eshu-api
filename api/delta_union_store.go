// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// DefaultDeltaUnionAdmission is the per-replica cap on in-flight
// completeness checks. Each check walks repositories serially through
// the graph runner, so admission at or below the graph concurrency cap
// means no walk loses its statement slot part-way, and two checks leave
// one of the three dedicated delta-union reader-pool connections spare
// for recycle and validate headroom (the statements run and close
// sequentially, so one check holds at most one connection).
const DefaultDeltaUnionAdmission = 2

// MinDeltaUnionAdmission is the smallest admission the boot accepts:
// one would serialize the lane behind a single operator call.
const MinDeltaUnionAdmission = 2

// DeltaUnionRequestBudget bounds one completeness check end to end. It
// equals the relay dispatch timeout and stays under the server write
// timeout (45 s), and it is what gives the graph runner the deadline it
// requires.
const DeltaUnionRequestBudget = 30 * time.Second

// DeltaUnionAdmission returns the admission for a graph runner whose
// in-flight statement cap is graphCap: min(DefaultDeltaUnionAdmission,
// graphCap).
func DeltaUnionAdmission(graphCap int) int {
	if graphCap < DefaultDeltaUnionAdmission {
		return graphCap
	}
	return DefaultDeltaUnionAdmission
}

// deltaUnionGuard decorates the checker in a fixed order: non-blocking
// admission, the request deadline, the inner check, then observation
// into the per-request note. It satisfies apilibadmin.DeltaUnionStore.
type deltaUnionGuard struct {
	inner  apilibadmin.DeltaUnionStore
	slots  chan struct{}
	cap    int
	budget time.Duration
}

// Compile-time proof the guard is a served store.
var _ apilibadmin.DeltaUnionStore = (*deltaUnionGuard)(nil)

// newDeltaUnionGuard wraps inner with admission slots.
func newDeltaUnionGuard(inner apilibadmin.DeltaUnionStore, admission int) *deltaUnionGuard {
	if admission <= 0 {
		admission = DefaultDeltaUnionAdmission
	}
	return &deltaUnionGuard{
		inner:  inner,
		slots:  make(chan struct{}, admission),
		cap:    admission,
		budget: DeltaUnionRequestBudget,
	}
}

// deltaUnionAdmissionError reports a full admission cap. It unwraps to
// apilib's retryable ErrGraphUnavailable, the face graphread's own
// overflow uses, so the hook answers 503 with Retry-After 2; the log
// line and counter carry the real reason.
type deltaUnionAdmissionError struct{ cap int }

func (e *deltaUnionAdmissionError) Error() string {
	return fmt.Sprintf("eshu-api: delta-union admission cap %d reached: %v", e.cap, apilibadmin.ErrGraphUnavailable)
}

func (e *deltaUnionAdmissionError) Unwrap() error { return apilibadmin.ErrGraphUnavailable }

// CheckDeltaUnionCompleteness runs the inner check under admission and
// the request budget, and records the outcome on the request note.
func (g *deltaUnionGuard) CheckDeltaUnionCompleteness(ctx context.Context, scopeIDs []string) (apilibadmin.DeltaUnionCompletenessReport, error) {
	note := deltaUnionNoteFrom(ctx)
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	default:
		note.fail(deltaUnionResultAdmission, deltaUnionStageAdmission, "admission_full")
		return apilibadmin.DeltaUnionCompletenessReport{}, &deltaUnionAdmissionError{cap: g.cap}
	}
	checkCtx, cancel := context.WithTimeout(ctx, g.budget)
	defer cancel()
	report, err := g.inner.CheckDeltaUnionCompleteness(checkCtx, scopeIDs)
	if err != nil {
		classifyDeltaUnionError(ctx, err, note)
		return apilibadmin.DeltaUnionCompletenessReport{}, err
	}
	note.succeed(report)
	return report, nil
}

// Structural views of the store-side typed errors. The api package
// reads them by method so it imports neither internal/adminread (and
// so never pgx) nor internal/graphread.
type (
	// deltaUnionStepError is the PG reader's typed failure.
	deltaUnionStepError interface {
		DeltaUnionStep() string
		SQLState() string
	}
	// deltaUnionUnconfiguredError marks a lane that cannot serve on
	// this instance (the PG reader refusing a hot standby).
	deltaUnionUnconfiguredError interface {
		DeltaUnionUnconfigured() bool
	}
	// deltaUnionGraphError is the graph runner's typed failure.
	deltaUnionGraphError interface {
		GraphReason() string
		GraphStatusCode() string
	}
)

// classifyDeltaUnionError files one failed check on note in the closed
// result vocabulary. reqCtx is the request context before the budget,
// so only the caller walking away counts as client_canceled.
func classifyDeltaUnionError(reqCtx context.Context, err error, note *deltaUnionNote) {
	var (
		step       deltaUnionStepError
		graph      deltaUnionGraphError
		unconfig   deltaUnionUnconfiguredError
		capErr     *apilibadmin.DeltaUnionCapError
		stage      = deltaUnionStageGraph
		reason     = "unclassified"
		neo4jCode  string
		sqlstate   string
		hasStepErr = errors.As(err, &step)
	)
	switch {
	case hasStepErr:
		stage, reason, sqlstate = deltaUnionStageActive, step.DeltaUnionStep(), step.SQLState()
		if errors.Is(err, context.DeadlineExceeded) {
			reason += "_deadline"
		}
	case errors.As(err, &graph):
		reason, neo4jCode = graph.GraphReason(), graph.GraphStatusCode()
	}
	result := deltaUnionResultFailed
	switch {
	case errors.As(err, &unconfig) && unconfig.DeltaUnionUnconfigured():
		result, reason = deltaUnionResultUnconfigured, "replica"
	case errors.As(err, &capErr):
		result, reason = deltaUnionResultCap, deltaUnionCapReason(capErr)
		if !hasStepErr {
			stage = deltaUnionStageValidate
		}
	case errors.Is(err, context.Canceled) && errors.Is(reqCtx.Err(), context.Canceled):
		result = deltaUnionResultCanceled
	case errors.Is(err, apilibadmin.ErrGraphUnavailable):
		result = deltaUnionResultGraphUnavailable
	case errors.Is(err, apilibadmin.ErrGraphReadDeadline):
		result = deltaUnionResultGraphDeadline
	}
	note.fail(result, stage, reason)
	note.neo4jCode, note.sqlstate = neo4jCode, sqlstate
}

// deltaUnionCapReason names which cap fired.
func deltaUnionCapReason(capErr *apilibadmin.DeltaUnionCapError) string {
	switch capErr.Unit {
	case "scopes":
		return "scope_cap"
	case "repositories":
		return "repo_cap"
	default:
		return "fact_row_cap"
	}
}
