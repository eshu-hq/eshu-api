// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package failureclass

import "errors"

type sqlStateError interface {
	SQLState() string
}

// RetryableError marks failures that should re-enter the durable queue instead
// of becoming terminal on the first failure.
type RetryableError interface {
	error
	Retryable() bool
}

// IsRetryable reports whether the supplied error earns bounded retry behavior.
func IsRetryable(err error) bool {
	var retryable RetryableError
	if errors.As(err, &retryable) {
		return retryable.Retryable()
	}
	_, transient := TransientSQLState(err)
	return transient
}

// TransientSQLState reports whether err carries a transient PostgreSQL SQLSTATE
// code that represents a temporary database unavailability or lock conflict.
func TransientSQLState(err error) (string, bool) {
	var stateErr sqlStateError
	if !errors.As(err, &stateErr) {
		return "", false
	}
	switch code := stateErr.SQLState(); code {
	case "57014", "55P03", "40P01", "40001", "57P01", "57P02", "57P03", "53300",
		"08000", "08001", "08003", "08004", "08006", "08007", "08P01":
		return code, true
	default:
		return "", false
	}
}
