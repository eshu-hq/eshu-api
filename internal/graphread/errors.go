// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"errors"
	"fmt"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

var (
	// ErrDeadlineRequired reports a Run whose context carries no deadline.
	// An unbounded graph read is a caller bug, never silently allowed.
	ErrDeadlineRequired = errors.New("graphread: read context is missing a deadline")
	// ErrGraphReadFailed is the unclassified-failure face: the read failed
	// for a reason that is neither unavailability nor a deadline, so the
	// apilib handler answers its fixed 500. Its text never carries driver
	// output.
	ErrGraphReadFailed = errors.New("graphread: graph read failed")
)

// Closed reason labels carried on ReadError. They are the only detail a
// log line or span may add to a sentinel.
const (
	reasonDeadline     = "deadline"
	reasonConnectivity = "connectivity"
	reasonTransient    = "transient"
	reasonServer       = "server"
	reasonDriver       = "driver"
	reasonUnclassified = "unclassified"
	reasonNoSession    = "no_session"
	reasonOverflow     = "overflow"
	reasonRefused      = "refused"
)

// ReadError is a classified graph-read failure. Classification consults the
// read context first (expired is the deadline verdict, canceled stays a
// cancel), then connectivity and transient server errors (unavailable,
// retried once by the Runner), then everything else (failed). It
// deliberately drops the driver's own error text: Bolt messages can quote hosts, statements, and
// credentials, so only the sentinel, a closed Reason, and the Neo.* status
// Code (when the server sent one) survive. Unwrap yields the sentinel, so
// errors.Is works against the apilib verdict sentinels.
type ReadError struct {
	// Sentinel is the apilib verdict sentinel or ErrGraphReadFailed.
	Sentinel error
	// Reason is one of the closed reason labels.
	Reason string
	// Code is the Neo.* status code, empty when the failure was not a
	// server response.
	Code string
	// statementMsg holds the server message ONLY for malformed-statement
	// errors (Neo.ClientError.Statement.*) so higher layers can redact and
	// return it via StatementRejection. It is never rendered in Error().
	statementMsg string
}

// Error renders the sentinel, reason, and status code only.
func (e *ReadError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%v (reason=%s code=%s)", e.Sentinel, e.Reason, e.Code)
	}
	return fmt.Sprintf("%v (reason=%s)", e.Sentinel, e.Reason)
}

// Unwrap returns the sentinel.
func (e *ReadError) Unwrap() error { return e.Sentinel }

// GraphReason returns the closed reason label. The route reads it by
// method for its log line, so it never imports this package.
func (e *ReadError) GraphReason() string { return e.Reason }

// GraphStatusCode returns the Neo.* status code, empty when none.
func (e *ReadError) GraphStatusCode() string { return e.Code }

// StatementMessage returns the raw server message for
// Neo.ClientError.Statement.* errors, empty for all other errors. Callers
// must redact it before logging or returning to a client.
func (e *ReadError) StatementMessage() string { return e.statementMsg }

// OverflowError reports that the in-flight statement cap is full. It
// unwraps to apilib's retryable ErrGraphUnavailable, so the pinned
// DeltaUnionGraphErrorHandler answers the retryable 503 with Retry-After.
// ErrGraphUnavailable (not ErrReaderRetryable) is the match: the cap guards
// the graph backend, and ErrReaderRetryable is the PG-reader face.
type OverflowError struct {
	// Cap is the concurrency cap that was full.
	Cap int
}

// Error renders the cap without any backend detail.
func (e *OverflowError) Error() string {
	return fmt.Sprintf("graphread: concurrency cap %d reached: %v", e.Cap, apilibadmin.ErrGraphUnavailable)
}

// Unwrap returns the apilib retryable sentinel.
func (e *OverflowError) Unwrap() error { return apilibadmin.ErrGraphUnavailable }

// GraphReason returns the closed reason label for a full cap.
func (e *OverflowError) GraphReason() string { return reasonOverflow }

// GraphStatusCode returns empty: an overflow never reached the server.
func (e *OverflowError) GraphStatusCode() string { return "" }
