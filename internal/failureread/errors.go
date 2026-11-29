// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package failureread

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// Closed step labels carried on ReadError. The api lanes read them through
// a structural view and log them beside the SQLSTATE.
const (
	// StepPrimary is the host's pg_is_in_recovery check.
	StepPrimary = "primary_check"
	// StepStore is core's reader: every statement it runs.
	StepStore = "store"
)

// ReadError is a failed collector-failure read: the closed step, the
// SQLSTATE when the server sent one, and the cause. Unwrap returns the
// cause, so context.Canceled and context.DeadlineExceeded stay visible to
// the lanes' 499 and fixed-500 mapping.
type ReadError struct {
	// Step is StepPrimary or StepStore.
	Step string
	// SQLStateCode is the five-character SQLSTATE, empty when the failure
	// was not a server error.
	SQLStateCode string
	// Err is the cause.
	Err error
}

// Error renders the step, the SQLSTATE, and the cause. The api lanes never
// log or answer it.
func (e *ReadError) Error() string {
	if e.SQLStateCode != "" {
		return fmt.Sprintf("failureread: collector failure read %s (sqlstate %s): %v", e.Step, e.SQLStateCode, e.Err)
	}
	return fmt.Sprintf("failureread: collector failure read %s: %v", e.Step, e.Err)
}

// Unwrap returns the cause.
func (e *ReadError) Unwrap() error { return e.Err }

// TerminalFailureStep returns the closed step label (the api structural
// view).
func (e *ReadError) TerminalFailureStep() string { return e.Step }

// SQLState returns the SQLSTATE, empty when none was sent.
func (e *ReadError) SQLState() string { return e.SQLStateCode }

// readError wraps cause for step with its SQLSTATE.
func readError(step string, cause error) *ReadError {
	e := &ReadError{Step: step, Err: cause}
	var pgErr *pgconn.PgError
	if errors.As(cause, &pgErr) {
		e.SQLStateCode = pgErr.Code
	}
	return e
}

// replicaError is the primary-only refusal.
type replicaError struct{}

func (replicaError) Error() string {
	return "failureread: collector failure reads require the primary; the reader DSN targets a hot standby"
}

// TerminalFailureUnconfigured reports that the lane cannot serve on this
// server: the api lanes answer the permanent not-configured 503.
func (replicaError) TerminalFailureUnconfigured() bool { return true }

// ErrReplica reports a read refused because the reader pool reached a hot
// standby, by the per-request check or the connect-time pin.
var ErrReplica error = replicaError{}

// ProjectionNotCurrentError is core's fail-closed refusal of an instance
// whose migration 367 projection is not current, in the shape the api
// lanes read. Kind and InstanceID are the trimmed request selectors, not
// core's fields (coreserve v0.3.0 does not export the type): for the
// collector-failures query they are always set; for the acknowledgements
// query they are empty unless the filter pinned them. The text is fixed and
// quotes neither.
type ProjectionNotCurrentError struct {
	// Kind is the collector kind the request named, or empty.
	Kind string
	// InstanceID is the instance the request named, or empty.
	InstanceID string
	// Err is core's refusal.
	Err error
}

// Error returns the fixed refusal text.
func (e *ProjectionNotCurrentError) Error() string {
	return "failureread: collector instance projection is not current"
}

// Unwrap returns core's refusal.
func (e *ProjectionNotCurrentError) Unwrap() error { return e.Err }

// TerminalFailureProjectionNotCurrent marks the refusal for the lanes'
// closed result label.
func (e *ProjectionNotCurrentError) TerminalFailureProjectionNotCurrent() bool { return true }

// ProjectionCollectorKind returns the refused kind as the request named it.
func (e *ProjectionNotCurrentError) ProjectionCollectorKind() string { return e.Kind }

// ProjectionInstanceID returns the refused instance as the request named
// it.
func (e *ProjectionNotCurrentError) ProjectionInstanceID() string { return e.InstanceID }
