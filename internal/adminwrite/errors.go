// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

// Sentinels for the pin refusals. They match through errors.Is on a
// ConnectError.
var (
	// ErrNotPrimary means the server is a standby.
	ErrNotPrimary = errors.New("adminwrite: server is not a primary")
	// ErrReadOnly means the primary is read-only.
	ErrReadOnly = errors.New("adminwrite: server is read-only")
	// ErrSuperuser means the login is a superuser.
	ErrSuperuser = errors.New("adminwrite: login is a superuser")
)

// Closed reason labels carried by ConnectError. The wiring labels
// outcomes with them; the set never grows with user input.
const (
	// ReasonCanceled is a canceled caller context.
	ReasonCanceled = "canceled"
	// ReasonTimeout is a deadline or network timeout.
	ReasonTimeout = "timeout"
	// ReasonSuperuser is the superuser refusal.
	ReasonSuperuser = "superuser"
	// ReasonNotPrimary is the standby refusal.
	ReasonNotPrimary = "not_primary"
	// ReasonReadOnly is the read-only primary refusal.
	ReasonReadOnly = "read_only"
	// ReasonAuth is a login failure (SQLSTATE class 28).
	ReasonAuth = "auth"
	// ReasonRefused is a dial the server host refused (a typed
	// ECONNREFUSED): nothing listens at the address.
	ReasonRefused = "refused"
	// ReasonDNS is a failed host lookup (a typed *net.DNSError).
	ReasonDNS = "dns"
	// ReasonUnavailable is every other connect failure.
	ReasonUnavailable = "unavailable"
)

// connectReasons is the closed reason set in classify order.
var connectReasons = []string{
	ReasonCanceled, ReasonTimeout, ReasonSuperuser, ReasonNotPrimary,
	ReasonReadOnly, ReasonAuth, ReasonRefused, ReasonDNS, ReasonUnavailable,
}

// ConnectReasons returns every label ConnectReason can return, in
// classify order. It returns a copy, so a caller can pre-register one
// series per label without the set growing at runtime.
func ConnectReasons() []string { return append([]string(nil), connectReasons...) }

// ConnectError is the only error a pool connect returns. Its text is fixed
// and carries the operation and a closed reason label, never the user,
// database, host, or port that raw driver text prints. The driver cause
// stays behind Unwrap so errors.Is and errors.As still classify; a logger
// that walks the chain instead of calling Error will see the driver text.
type ConnectError struct {
	op       Operation
	reason   string
	sqlState string
	cause    error
}

// Error returns the fixed, redacted text.
func (e *ConnectError) Error() string {
	return fmt.Sprintf("adminwrite: %s writer connect failed (reason=%s)", e.op, e.reason)
}

// Unwrap returns the driver cause.
func (e *ConnectError) Unwrap() error { return e.cause }

// Operation names the pool that failed to connect.
func (e *ConnectError) Operation() Operation { return e.op }

// Reason is the closed label for the failure.
func (e *ConnectError) Reason() string { return e.reason }

// SQLState is the server SQLSTATE when the cause carries one, else empty.
func (e *ConnectError) SQLState() string { return e.sqlState }

func newConnectError(op Operation, cause error) *ConnectError {
	e := &ConnectError{op: op, cause: cause}
	e.reason, e.sqlState = ConnectReason(cause)
	return e
}

// ConnectReason classifies a pool connect error into one of the closed
// Reason labels and returns the server SQLSTATE when the error carries
// one. It is exported so internal/authwrite labels its own redacted
// connect errors with the same closed set instead of a copy.
func ConnectReason(err error) (reason, sqlState string) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		sqlState = pgErr.Code
	}
	return classify(err, sqlState), sqlState
}

// classify picks the reason in a fixed order: context first, then the pin
// refusals, then the login class, then the refused dial and the failed
// lookup, then everything else. refused and dns match typed errors only
// (errors.Is ECONNREFUSED, errors.As *net.DNSError), never driver text,
// so an untyped failure stays unavailable rather than under-counting a
// label. There is no tls label: pgx reports a server that refuses TLS
// with an untyped error.
func classify(err error, sqlState string) string {
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, context.Canceled):
		return ReasonCanceled
	case errors.Is(err, context.DeadlineExceeded) || pgconn.Timeout(err):
		return ReasonTimeout
	case errors.Is(err, ErrSuperuser):
		return ReasonSuperuser
	case errors.Is(err, ErrNotPrimary):
		return ReasonNotPrimary
	case errors.Is(err, ErrReadOnly):
		return ReasonReadOnly
	case strings.HasPrefix(sqlState, "28"):
		return ReasonAuth
	case errors.Is(err, syscall.ECONNREFUSED):
		return ReasonRefused
	case errors.As(err, &dnsErr):
		return ReasonDNS
	default:
		return ReasonUnavailable
	}
}

// redactingConnector wraps the inner connector so every Connect error
// goes through the pool family's wrap (a ConnectError here, the
// authwrite ConnectError there).
type redactingConnector struct {
	wrap  func(error) error
	inner driver.Connector
}

func (c redactingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		if c.wrap != nil {
			if wrapped := c.wrap(err); wrapped != nil {
				return nil, wrapped
			}
		}
		return nil, err
	}
	return conn, nil
}

func (c redactingConnector) Driver() driver.Driver { return c.inner.Driver() }
