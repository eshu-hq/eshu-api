// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicecatalogread

import (
	"database/sql"
	"database/sql/driver"
	"errors"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// OpenOptions are the boot's hooks on the reader pool. Both are optional.
type OpenOptions struct {
	// Connector wraps the raw pgx stdlib connector (the boot
	// installs core's bounded connector). A hook that returns nil
	// makes Open fail. The span connector wraps outside it, so a
	// span fires per statement core's handler runs.
	Connector func(driver.Connector) driver.Connector
	// OnConnectFailure counts one failed connect by its closed
	// reason. It must be safe for concurrent use.
	OnConnectFailure func(reason string)
}

// ConnectError is the only error a reader pool connect returns. Its text
// is fixed and carries a closed reason, never the user, database, host,
// or port that raw driver text prints. The driver cause stays behind
// Unwrap, so errors.Is(err, adminwrite.ErrNotPrimary) still classifies
// a standby.
type ConnectError struct {
	reason   string
	sqlState string
	cause    error
}

// Error returns the fixed, redacted text.
func (e *ConnectError) Error() string {
	return "servicecatalogread: connect failed: " + e.reason
}

// Reason is the closed label (adminwrite.ConnectReason).
func (e *ConnectError) Reason() string { return e.reason }

// SQLState is the server SQLSTATE when the cause carries one, else empty.
func (e *ConnectError) SQLState() string { return e.sqlState }

// Unwrap returns the driver cause.
func (e *ConnectError) Unwrap() error { return e.cause }

// ConnectReasons returns every closed reason a ConnectError can carry, in
// classify order, so boot can pre-register one connect-failure series
// per reason. It returns a copy.
func ConnectReasons() []string {
	return adminwrite.ConnectReasons()
}

// Open builds the lazily connecting, primary-pinned reader pool. It never
// dials and never pings; the boot's Probe opens the first connection and
// enforces the primary pin, search_path=public, and non-superuser gate.
func Open(cfg Config, opts OpenOptions) (*sql.DB, error) {
	if !cfg.Configured() {
		return nil, errors.New("servicecatalogread: configuration has no DSN")
	}
	wrapConnectErr := func(err error) error {
		reason, sqlState := adminwrite.ConnectReason(err)
		if opts.OnConnectFailure != nil {
			opts.OnConnectFailure(reason)
		}
		return &ConnectError{reason: reason, sqlState: sqlState, cause: err}
	}
	wrapConnector := func(inner driver.Connector) driver.Connector {
		c := inner
		if opts.Connector != nil {
			c = opts.Connector(c)
			if c == nil {
				return nil
			}
		}
		return codeflowread.WrapConnectorWithName(c, readSpanName)
	}
	return adminwrite.OpenPinnedWith(cfg.conn, appName, cfg.maxConns, wrapConnectErr, wrapConnector)
}
