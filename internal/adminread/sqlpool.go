// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"database/sql"
)

// Rows is the minimal row cursor every query in this package reads:
// Next, Scan, Err, and Close. Real pgx rows and *sql.Rows (through
// sqlRows) both satisfy it, and the pgx/v5/stdlib driver keeps
// *pgconn.PgError in the error chain, so errors.As keeps working
// unchanged on the shared read pool (#889).
type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// sqlRows adapts *sql.Rows to Rows: database/sql's Close returns an
// error the pgx-shaped call sites discard.
type sqlRows struct{ rows *sql.Rows }

func (r sqlRows) Next() bool             { return r.rows.Next() }
func (r sqlRows) Scan(dest ...any) error { return r.rows.Scan(dest...) }
func (r sqlRows) Err() error             { return r.rows.Err() }
func (r sqlRows) Close()                 { _ = r.rows.Close() }

// sqlDBPool adapts the shared cohesive read pool (*sql.DB from
// internal/pgpools, role Read) to Pool. Close is a no-op: the boot
// owns the shared pool and closes it once on drain, so a store
// close can never pull the pool from under the other lanes.
type sqlDBPool struct{ db *sql.DB }

func (p sqlDBPool) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := p.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return sqlRows{rows: rows}, nil
}

func (p sqlDBPool) Close() {}

// NewStoreFromSQLDB binds the store to the shared cohesive read
// pool. It returns nil for a nil db so the boot can never attach a
// store that cannot read. The store never owns or closes db.
func NewStoreFromSQLDB(db *sql.DB) *Store {
	if db == nil {
		return nil
	}
	return newStore(sqlDBPool{db: db})
}
