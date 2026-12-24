// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"fmt"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// coreTextBoundedBudget is the cause text pinned core attaches to its
// own bounded graph-read deadline (pin querycontract/graph_query_name.go,
// errBoundedGraphReadBudget, set by WithBoundedGraphReadDeadlineFor). The
// pinned coreserve does not export the sentinel, so the runner matches it
// by text, the same identity bridge CoreGraphError uses.
const coreTextBoundedBudget = "bounded graph read budget expired"

// ForFindingsLane returns the findings lane's runner: q derived with
// FindingsSpanName, sharing q's sessions, slots semaphore, and
// statement policy. It is the one derivation cmd/eshu-api's findings
// boot and every findings test fake use, so a fake cannot drift from
// the policy production serves under. q itself is not modified; a nil
// q returns nil.
func (q *QueryRunner) ForFindingsLane() *QueryRunner {
	return q.WithSpanName(FindingsSpanName)
}

// ForRuntimeDeclarationsLane returns the runtime-declarations lane's
// runner (POST /api/v0/runtime-declarations/query,
// eshu-hq/eshu-api#440): q derived with RuntimeDeclarationsSpanName,
// sharing q's sessions, slots semaphore, and statement policy. It is
// the one derivation cmd/eshu-api's runtime-declarations boot and
// parity tests use, so fakes cannot drift from the policy production
// serves under. q itself is not modified; a nil q returns nil.
func (q *QueryRunner) ForRuntimeDeclarationsLane() *QueryRunner {
	return q.WithSpanName(RuntimeDeclarationsSpanName)
}

// ForGraphEntitiesLane returns the graph-entities lane's runner
// (eshu-hq/eshu-api#229): q derived with GraphEntitiesSpanName,
// sharing q's sessions, slots semaphore, and statement policy. It is
// the one derivation cmd/eshu-api's graph-entities boot and test fakes
// use. q itself is not modified; a nil q returns nil.
func (q *QueryRunner) ForGraphEntitiesLane() *QueryRunner {
	return q.WithSpanName(GraphEntitiesSpanName)
}

// ForEcosystemLane returns the ecosystem lane's runner
// (eshu-hq/eshu-api#219 GET /api/v0/ecosystem/overview and #407 POST
// /api/v0/ecosystem/graph-summary): q derived with EcosystemSpanName,
// sharing q's sessions, slots semaphore, and statement policy. It is
// the one derivation cmd/eshu-api's ecosystem boot and test fakes use.
// q itself is not modified; a nil q returns nil.
func (q *QueryRunner) ForEcosystemLane() *QueryRunner {
	return q.WithSpanName(EcosystemSpanName)
}

// ForEntitiesLane returns the entities compute lane's runner
// (eshu-hq/eshu-api#220, #408): q derived with EntitiesSpanName,
// sharing q's sessions, slots semaphore, and statement policy. It is
// the one derivation cmd/eshu-api's entities boot and test fakes use.
// q itself is not modified; a nil q returns nil.
func (q *QueryRunner) ForEntitiesLane() *QueryRunner {
	return q.WithSpanName(EntitiesSpanName)
}

// isCoreBoundedBudget reports whether ctx's expired deadline is core's
// bounded graph-read budget rather than a plain caller deadline.
// context.Cause resolves to the innermost expired deadline's own cause,
// so a shorter caller deadline inside a bounded context is still plain.
func isCoreBoundedBudget(ctx context.Context) bool {
	cause := context.Cause(ctx)
	return cause != nil && cause.Error() == coreTextBoundedBudget
}

// classifyCore maps a read failure onto the bridged core face. parent
// is the caller's context; ctx is the context the failure happened under
// (the read context, or parent itself before one is derived).
//
// Parent is always consulted first, matching core's graphReadResult
// (pin neo4j_read_policy.go): an expired plain caller deadline returns
// the raw context.DeadlineExceeded and a caller cancel returns the raw
// context.Canceled; only core's bounded graph-read budget
// (coreTextBoundedBudget) falls through to the bridged deadline face.
// Otherwise the read context decides: an expired read context (the
// runner's own per-statement budget) is the deadline verdict (keeping a
// server Neo.* code when the failure carried one); a canceled one stays
// a cancel.
//
// The session layer already classified driver failures into a neutral
// ReadError (sentinel + closed reason + Neo.* code, see mapDriverError);
// the delta Runner keeps mapping those to the apilib verdicts while this
// runner re-faces the same verdict for core's handlers. Anything
// unrecognized becomes the failed face. Driver text never survives: only
// the bridged text, reason, and code do.
func (q *QueryRunner) classifyCore(parent, ctx context.Context, err error) error {
	if parentErr := parent.Err(); parentErr != nil {
		if !errors.Is(parentErr, context.DeadlineExceeded) || !isCoreBoundedBudget(parent) {
			return parentErr
		}
	}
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
