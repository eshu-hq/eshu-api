// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
)

// Pool is the query surface Store reads through: the shared
// cohesive read pool (NewStoreFromSQLDB, #889) in production, fakes in unit tests. It mirrors the core reader seam
// (db.Queryer): the store owns the SQL, the pool owns the wire. It is
// exported so the zero-core proof can drive the real store read path
// over a fake pool without a live database.
type Pool interface {
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	Close()
}

// pool is the pre-export name kept as an alias so existing call sites
// read unchanged.
type pool = Pool

// Store is the reader-role PG WorkItemStore: one pool authenticated
// as the SELECT-only role, serving the bounded work-items list. It
// satisfies apilibadmin.WorkItemStore.
type Store struct {
	pool pool
	// deltaUnionFactRowCap overrides DefaultDeltaUnionFactRowCap for
	// the delta-union ACTIVE read (deltaunion.go); zero keeps the
	// default. In-package tests lower it.
	deltaUnionFactRowCap int
	// deltaUnionScopeCap overrides DefaultDeltaUnionScopeCap for the
	// delta-union ACTIVE read (deltaunion.go); zero keeps the default.
	// In-package tests lower it.
	deltaUnionScopeCap int
}

// newStore binds an open pool. Production binds the shared read
// pool through NewStoreFromSQLDB; the zero-core proof binds a fake pool through
// NewStoreFromPool to prove the real read path without a live
// database.
func newStore(p pool) *Store {
	return &Store{pool: p}
}

// NewStoreFromPool binds an already-open pool. Production binds
// through NewStoreFromSQLDB; the proof harness binds a fake pool here so
// the P-READ span evidence can only come from the real store read
// path, never from a fake WorkItemStore.
func NewStoreFromPool(p Pool) *Store {
	return newStore(p)
}

// Close drains the reader pool. The binary holds the store for the
// process lifetime, so this runs at shutdown only.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}
