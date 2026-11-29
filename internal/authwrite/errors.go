// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

// ConnectError is the only error a pool connect returns. Its text is
// fixed and carries the pool and a closed reason label (the
// adminwrite.Reason* set), never the user, database, host, or port that
// raw driver text prints. The driver cause stays behind Unwrap, so
// errors.Is matches the adminwrite pin sentinels (ErrNotPrimary,
// ErrReadOnly, ErrSuperuser) and errors.As still finds a pgconn error; a
// logger that walks the chain instead of calling Error will see the
// driver text.
type ConnectError struct {
	pool     Pool
	reason   string
	sqlState string
	cause    error
}

// Error returns the fixed, redacted text.
func (e *ConnectError) Error() string {
	return fmt.Sprintf("authwrite: %s pool connect failed (reason=%s)", e.pool, e.reason)
}

// Unwrap returns the driver cause.
func (e *ConnectError) Unwrap() error { return e.cause }

// Pool names the pool that failed to connect.
func (e *ConnectError) Pool() Pool { return e.pool }

// Reason is the closed label for the failure.
func (e *ConnectError) Reason() string { return e.reason }

// SQLState is the server SQLSTATE when the cause carries one, else empty.
func (e *ConnectError) SQLState() string { return e.sqlState }

// ConnectReasons returns every label a ConnectError can carry, in
// classify order: the adminwrite closed set, which this package labels
// with. The boot pre-registers one connect-failure series per label from
// it, so cmd/eshu-api never imports the writer package.
func ConnectReasons() []string { return adminwrite.ConnectReasons() }

func newConnectError(pool Pool, cause error) *ConnectError {
	e := &ConnectError{pool: pool, cause: cause}
	e.reason, e.sqlState = adminwrite.ConnectReason(cause)
	return e
}
