// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"database/sql"
	"database/sql/driver"
)

// The governance audit pool (eshu-hq/eshu-api#336). Core appends the admin
// mutation audit events through a role separate from every operation role,
// so the audit pool has its own DSN, its own login, and its own ceiling.
const (
	// AuditDSNEnv carries the audit role's DSN.
	AuditDSNEnv = envPrefix + "AUDIT_DSN"
	// AuditMaxConnsEnv carries the audit pool ceiling.
	AuditMaxConnsEnv = envPrefix + "AUDIT_MAX_CONNS"
	// DefaultAuditMaxConns is the audit ceiling when AUDIT_MAX_CONNS is
	// not given. It is a design default, not a measured value.
	DefaultAuditMaxConns = 2
)

// auditPool is the label the audit pool carries in renderings, in its
// application_name, and in its ConnectError. It is not an Operation in the
// closed set: Valid reports false for it.
const auditPool Operation = "audit"

// loadOptions is the LoadConfig option set.
type loadOptions struct{ audit bool }

// LoadOption changes what LoadConfig reads.
type LoadOption func(*loadOptions)

// WithAuditPool makes LoadConfig read the audit variables as well, when at
// least one operation is enabled. A missing audit DSN leaves the audit
// pool absent; it is not an error.
func WithAuditPool() LoadOption {
	return func(o *loadOptions) { o.audit = true }
}

// AuditConfigured reports whether the audit pool has a DSN.
func (c Config) AuditConfigured() bool { return c.audit != nil }

// AuditMaxConns is the audit pool ceiling, or zero when it is absent.
func (c Config) AuditMaxConns() int {
	if c.audit == nil {
		return 0
	}
	return c.audit.maxConns
}

// openOptions is the Open option set.
type openOptions struct {
	connector func(driver.Connector) driver.Connector
}

// OpenOption changes how Open builds its pools.
type OpenOption func(*openOptions)

// WithConnector wraps the pgx stdlib connector of every pool Open builds
// with wrap, so a caller can install core's bounded connector without this
// package importing it. The redacting connector stays outside wrap, so a
// connect error is still a ConnectError. A nil wrap changes nothing; a wrap
// that returns nil makes Open fail.
func WithConnector(wrap func(driver.Connector) driver.Connector) OpenOption {
	return func(o *openOptions) { o.connector = wrap }
}

// AuditDB returns the audit pool. It reports false when the audit pool is
// absent.
func (p *Pools) AuditDB() (*sql.DB, bool) {
	if p.audit == nil {
		return nil, false
	}
	return p.audit, true
}
