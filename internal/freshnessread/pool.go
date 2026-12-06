// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshnessread

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// OpenOptions configures pool opening hooks for testing or instrumentation.
type OpenOptions struct {
	// Connector optionally wraps the stdlib connector before query span
	// instrumentation is attached.
	Connector func(driver.Connector) driver.Connector
	// OnConnectFailure is invoked once per failed connection attempt with
	// a redacted ConnectReason string.
	OnConnectFailure func(reason string)
}

// ConnectError is a redacted error returned when opening or acquiring a
// connection on the primary-pinned freshness reader pool fails.
type ConnectError struct {
	reason   string
	sqlState string
	cause    error
}

// Error returns a redacted description that excludes DSN credentials.
func (e *ConnectError) Error() string {
	if e.sqlState != "" {
		return fmt.Sprintf("freshness reader connect failed (%s, sqlstate %s)", e.reason, e.sqlState)
	}
	return fmt.Sprintf("freshness reader connect failed (%s)", e.reason)
}

// Unwrap exposes sentinel primary-pinning errors (such as
// adminwrite.ErrNotPrimary) without exposing raw driver strings.
func (e *ConnectError) Unwrap() error {
	if errors.Is(e.cause, adminwrite.ErrNotPrimary) {
		return adminwrite.ErrNotPrimary
	}
	if errors.Is(e.cause, adminwrite.ErrSuperuser) {
		return adminwrite.ErrSuperuser
	}
	if errors.Is(e.cause, adminwrite.ErrReadOnly) {
		return adminwrite.ErrReadOnly
	}
	return nil
}

// Reason returns the classified adminwrite connect failure reason.
func (e *ConnectError) Reason() string {
	return e.reason
}

// SQLState returns the PostgreSQL SQLSTATE code when available.
func (e *ConnectError) SQLState() string {
	return e.sqlState
}

// ConnectReasons returns the bounded set of connection failure reasons
// emitted by Open.
func ConnectReasons() []string {
	return adminwrite.ConnectReasons()
}

// Open constructs a lazy primary-pinned *sql.DB pool from cfg.
func Open(cfg Config, opts OpenOptions) (*sql.DB, error) {
	if !cfg.Configured() {
		return nil, errors.New("freshnessread: cannot open unconfigured pool")
	}
	var hookErr error
	wrap := func(inner driver.Connector) driver.Connector {
		c := inner
		if opts.Connector != nil {
			c = opts.Connector(c)
			if c == nil {
				hookErr = errors.New("freshnessread: Connector hook returned nil")
				return nil
			}
		}
		return codeflowread.WrapConnectorWithName(c, ReadSpanName)
	}
	onConnectErr := func(err error) error {
		reason, sqlState := adminwrite.ConnectReason(err)
		if opts.OnConnectFailure != nil {
			opts.OnConnectFailure(reason)
		}
		return &ConnectError{
			reason:   reason,
			sqlState: sqlState,
			cause:    err,
		}
	}
	db, err := adminwrite.OpenPinnedWith(cfg.conn, appName, cfg.maxConns, onConnectErr, wrap)
	if hookErr != nil {
		if db != nil {
			_ = db.Close()
		}
		return nil, hookErr
	}
	if err != nil {
		return nil, err
	}
	return db, nil
}
