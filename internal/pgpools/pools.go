// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
)

// OpenOptions are the boot's hooks on the pools. Every field is
// optional.
type OpenOptions struct {
	// Connector wraps the raw pgx stdlib connector of every pool
	// (the boot installs core's bounded connector). A hook that
	// returns nil makes Open fail.
	Connector func(driver.Connector) driver.Connector
	// OnConnectFailure counts one failed connect by role and its
	// closed reason. It must be safe for concurrent use.
	OnConnectFailure func(role Role, reason string)
	// ReadSpanName, when set, wraps the read pool so each query
	// emits one store span under this name (WrapReadSpanConnector).
	ReadSpanName string
}

// Pools holds one lazily connecting, primary-pinned *sql.DB per
// configured role. A nil *Pools holds nothing and every accessor
// reports that, so flag-off wiring can read it unconditionally.
type Pools struct {
	dbs   map[Role]*sql.DB
	maxes map[Role]int
}

// Open builds one pool per configured role. It never dials and never
// pings: sql.OpenDB connects on first use, so a primary outage
// cannot block API boot. An empty Config opens nothing. A failure
// closes every pool already built.
func Open(cfg Config, opts OpenOptions) (*Pools, error) {
	p := &Pools{
		dbs:   make(map[Role]*sql.DB, len(cfg.entries)),
		maxes: make(map[Role]int, len(cfg.entries)),
	}
	for _, e := range cfg.entries {
		if e.conn == nil {
			_ = p.Close()
			return nil, fmt.Errorf("pgpools: %s has no connection configuration", e.role)
		}
		role := e.role
		spanName := ""
		if role == Read {
			spanName = opts.ReadSpanName
		}
		count := opts.OnConnectFailure
		db, err := openPinned(e.conn, role.AppName(), e.maxConns, func(err error) error {
			ce := newConnectError(role, err)
			if count != nil {
				count(role, ce.reason)
			}
			return ce
		}, opts.Connector, spanName)
		if err != nil {
			_ = p.Close()
			return nil, err
		}
		p.dbs[role] = db
		p.maxes[role] = e.maxConns
	}
	return p, nil
}

// DB returns the pool for role. It reports false when the role is
// not configured or p is nil.
func (p *Pools) DB(role Role) (*sql.DB, bool) {
	if p == nil {
		return nil, false
	}
	db, ok := p.dbs[role]
	return db, ok
}

// AuditOr returns the audit pool when one is configured, else the
// fallback role's pool. It reports false when neither is configured.
// Audit appends route through it: callers pass AuthWrite or
// AdminWrite as the fallback for their family.
func (p *Pools) AuditOr(fallback Role) (*sql.DB, bool) {
	if db, ok := p.DB(AuditWrite); ok {
		return db, true
	}
	return p.DB(fallback)
}

// Configured lists the open pools in stable order, or nil when p is
// nil.
func (p *Pools) Configured() []Role {
	if p == nil {
		return nil
	}
	out := make([]Role, 0, len(p.dbs))
	for _, role := range roleOrder {
		if _, ok := p.dbs[role]; ok {
			out = append(out, role)
		}
	}
	return out
}

// MaxConns is the ceiling for role, or zero when it is absent or p
// is nil.
func (p *Pools) MaxConns(role Role) int {
	if p == nil {
		return 0
	}
	return p.maxes[role]
}

// PerReplicaConns is the sum of the open pool ceilings, or zero when
// p is nil.
func (p *Pools) PerReplicaConns() int {
	total := 0
	for _, role := range p.Configured() {
		total += p.maxes[role]
	}
	return total
}

// Stats returns the database/sql statistics for role, or the zero
// value when it is absent or p is nil. The wiring emits these as
// gauges labeled with the role's PoolLabel.
func (p *Pools) Stats(role Role) sql.DBStats {
	if db, ok := p.DB(role); ok {
		return db.Stats()
	}
	return sql.DBStats{}
}

// Close closes every pool in reverse open order (audit first, read
// last). It is safe to call more than once and on a nil p: closing a
// closed *sql.DB returns nil.
func (p *Pools) Close() error {
	if p == nil {
		return nil
	}
	var errs []error
	for i := len(roleOrder) - 1; i >= 0; i-- {
		role := roleOrder[i]
		if db, ok := p.dbs[role]; ok {
			if err := db.Close(); err != nil {
				errs = append(errs, fmt.Errorf("pgpools: close %s pool: %w", role, err))
			}
		}
	}
	return errors.Join(errs...)
}
