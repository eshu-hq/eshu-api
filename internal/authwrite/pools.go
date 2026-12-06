// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

// Pools holds one lazily connecting, primary-pinned *sql.DB per
// configured pool. A nil *Pools is valid and holds nothing, so the
// telemetry leaf can read Configured, MaxConns, and Stats with the flag
// off.
type Pools struct {
	dbs   map[Pool]*sql.DB
	maxes map[Pool]int
	// observer is the late-bound connect-failure observer
	// (SetConnectObserver), loaded only when a connect fails. It sits
	// behind a pointer because the renderers take Pools by value.
	observer *atomic.Pointer[ConnectObserver]
}

// Open builds one pool per configured entry through adminwrite.OpenPinned,
// the shared primary pin. It never dials and never pings: sql.OpenDB
// connects on first use, so a primary outage cannot block API boot. An
// empty Config opens nothing.
func Open(cfg Config) (*Pools, error) {
	return OpenWith(cfg, nil)
}

// OpenWith builds one pool per configured entry through adminwrite.OpenPinnedWith
// so the boot can compose core's bounded connector around the pgx connector
// while keeping the redacting ConnectError wrapper outermost.
func OpenWith(cfg Config, connector func(driver.Connector) driver.Connector) (*Pools, error) {
	p := &Pools{
		dbs:      make(map[Pool]*sql.DB, len(cfg.entries)),
		maxes:    make(map[Pool]int, len(cfg.entries)),
		observer: new(atomic.Pointer[ConnectObserver]),
	}
	for _, e := range cfg.entries {
		if e.conn == nil {
			_ = p.Close()
			return nil, fmt.Errorf("authwrite: %s has no connection configuration", e.pool)
		}
		pool := e.pool
		// The redacting connector calls this wrap exactly once per failed
		// connect, the background opener's included, so it is the one
		// place a failure count can sit: dial, TLS, and login failures
		// never reach a pgx connect hook.
		db, err := adminwrite.OpenPinnedWith(e.conn, pool.AppName(), e.maxConns, func(err error) error {
			ce := newConnectError(pool, err)
			p.connectFailed(pool, ce.reason)
			return ce
		}, connector)
		if err != nil {
			_ = p.Close()
			return nil, err
		}
		p.dbs[pool] = db
		p.maxes[pool] = e.maxConns
	}
	return p, nil
}

// DB returns the pool for pool. It reports false when the pool is
// absent or p is nil.
func (p *Pools) DB(pool Pool) (*sql.DB, bool) {
	if p == nil {
		return nil, false
	}
	db, ok := p.dbs[pool]
	return db, ok
}

// Configured lists the open pools in stable order, or nil when p is nil.
func (p *Pools) Configured() []Pool {
	if p == nil {
		return nil
	}
	out := make([]Pool, 0, len(p.dbs))
	for _, pool := range order {
		if _, ok := p.dbs[pool]; ok {
			out = append(out, pool)
		}
	}
	return out
}

// MaxConns is the ceiling for pool, or zero when it is absent or p is
// nil.
func (p *Pools) MaxConns(pool Pool) int {
	if p == nil {
		return 0
	}
	return p.maxes[pool]
}

// Stats returns the database/sql statistics for pool, or the zero value
// when it is absent or p is nil. The telemetry leaf emits these as
// gauges labeled with the closed pool set.
func (p *Pools) Stats(pool Pool) sql.DBStats {
	if db, ok := p.DB(pool); ok {
		return db.Stats()
	}
	return sql.DBStats{}
}

// Close closes every pool. It is safe to call more than once and on a
// nil p: closing a closed *sql.DB returns nil.
func (p *Pools) Close() error {
	if p == nil {
		return nil
	}
	var errs []error
	for _, pool := range order {
		if db, ok := p.dbs[pool]; ok {
			if err := db.Close(); err != nil {
				errs = append(errs, fmt.Errorf("authwrite: close %s pool: %w", pool, err))
			}
		}
	}
	return errors.Join(errs...)
}
