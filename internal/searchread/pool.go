// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

const (
	applicationName = "eshu-api-search-read"
	readSpanName    = "search read"
)

// OpenOptions are the boot's hooks on the reader pool. Both are optional.
type OpenOptions struct {
	// Connector wraps the raw pgx stdlib connector (the boot installs core's
	// bounded connector). A hook that returns nil makes Open fail. The span
	// connector wraps outside it so each statement emits a "search read"
	// postgresql/read span.
	Connector func(driver.Connector) driver.Connector
	// OnConnectFailure counts one failed connect by its closed reason.
	OnConnectFailure func(reason string)
}

// ConnectError is the only error a reader pool connect returns. Its text is
// fixed and carries a closed reason, never host/user/database/port strings.
// The underlying cause stays behind Unwrap so errors.Is/errors.As classify
// adminwrite.ErrNotPrimary and SQLSTATEs cleanly.
type ConnectError struct {
	reason   string
	sqlState string
	err      error
}

// Error returns the fixed, redacted text.
func (e *ConnectError) Error() string {
	return fmt.Sprintf("searchread: primary connect failed (reason=%s)", e.reason)
}

// Reason is the closed label from adminwrite.ConnectReason.
func (e *ConnectError) Reason() string {
	return e.reason
}

// SQLState is the server SQLSTATE when the cause carries one, else empty.
func (e *ConnectError) SQLState() string {
	return e.sqlState
}

// Unwrap returns the underlying connect cause.
func (e *ConnectError) Unwrap() error {
	return e.err
}

// ConnectReasons returns every closed reason a ConnectError can carry, in
// classify order, so boot telemetry pre-registers one series per reason.
func ConnectReasons() []string {
	return adminwrite.ConnectReasons()
}

// Open builds the lazily connecting, primary-pinned reader pool. It never dials
// and never pings. Superuser, standby, and read-only primaries are refused at
// first connect with search_path=public forced.
func Open(cfg Config, opts OpenOptions) (*sql.DB, error) {
	if !cfg.Configured() {
		return nil, errors.New("searchread: pool is not configured")
	}
	wrapErr := func(err error) error {
		if err == nil {
			return nil
		}
		reason, sqlState := adminwrite.ConnectReason(err)
		if opts.OnConnectFailure != nil {
			opts.OnConnectFailure(reason)
		}
		return &ConnectError{reason: reason, sqlState: sqlState, err: err}
	}
	wrapConn := func(inner driver.Connector) driver.Connector {
		next := inner
		if opts.Connector != nil {
			next = opts.Connector(inner)
			if next == nil {
				return nil
			}
		}
		return codeflowread.WrapConnectorWithName(next, readSpanName)
	}
	return adminwrite.OpenPinnedWith(cfg.parsed, applicationName, cfg.maxConns, wrapErr, wrapConn)
}
