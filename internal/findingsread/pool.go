// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"database/sql"
	"database/sql/driver"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// readSpanName is the store span every statement on the findings
// pool emits: one postgresql/read span per statement the library
// runs, so a list request yields one span.
const readSpanName = "findings read"

// OpenOptions are the boot's hooks on the reader pool. Both are optional.
type OpenOptions struct {
	// Connector wraps the raw pgx stdlib connector (the boot installs
	// core's bounded connector). A hook that returns nil makes Open
	// fail. The span connector wraps outside it, so a span fires per
	// statement the library runs.
	Connector func(driver.Connector) driver.Connector
	// OnConnectFailure counts one failed connect by its closed reason. It
	// must be safe for concurrent use.
	OnConnectFailure func(reason string)
}

// Open builds the lazily connecting, primary-pinned reader pool. It never
// dials and never pings: a primary outage cannot block the boot. Every
// connection starts with search_path=public and refuses a superuser login,
// a standby, and a read-only primary (adminwrite's pin). An absent Config
// is refused.
//
// The span shape is codeflowread's (one postgresql/read span per
// statement, recorded through the statement's own context), labeled
// readSpanName.
func Open(cfg Config, opts OpenOptions) (*sql.DB, error) {
	if !cfg.Configured() {
		return nil, fmt.Errorf("findingsread: %s is not set", DSNEnv)
	}
	count := opts.OnConnectFailure
	wrap := opts.Connector
	return adminwrite.OpenPinnedWith(cfg.conn, appName, cfg.maxConns, func(err error) error {
		ce := newConnectError(err)
		if count != nil {
			count(ce.reason)
		}
		return ce
	}, func(inner driver.Connector) driver.Connector {
		if wrap != nil {
			inner = wrap(inner)
			if inner == nil {
				return nil
			}
		}
		return codeflowread.WrapConnectorWithName(inner, readSpanName)
	})
}

// ConnectReasons returns every closed reason a ConnectError can carry, in
// classify order, so the boot can pre-register one connect-failure series
// per reason. It returns a copy.
func ConnectReasons() []string { return adminwrite.ConnectReasons() }

// ConnectError is the only error a reader pool connect returns. Its text is
// fixed and carries a closed reason, never the user, database, host, or
// port that raw driver text prints. The driver cause stays behind Unwrap,
// so errors.Is(err, adminwrite.ErrNotPrimary) still classifies a standby.
// This guarantee covers the returned error only: the core operator
// connect log the boot's bounded connector emits carries the raw pgx
// text (user, database, host, port — never the password), inherited
// behavior identical on every sibling lane.
type ConnectError struct {
	reason   string
	sqlState string
	cause    error
}

func newConnectError(cause error) *ConnectError {
	e := &ConnectError{cause: cause}
	e.reason, e.sqlState = adminwrite.ConnectReason(cause)
	return e
}

// Error returns the fixed, redacted text.
func (e *ConnectError) Error() string {
	return fmt.Sprintf("findingsread: reader connect failed (reason=%s)", e.reason)
}

// Unwrap returns the driver cause.
func (e *ConnectError) Unwrap() error { return e.cause }

// Reason is the closed label (adminwrite.ConnectReason). The boot's probe
// policy reads it as connect_<reason>.
func (e *ConnectError) Reason() string { return e.reason }

// SQLState is the server SQLSTATE when the cause carries one, else empty.
func (e *ConnectError) SQLState() string { return e.sqlState }
