// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgutil

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// SQLDB adapts a *sql.DB into the combined storage interface surface.
type SQLDB struct {
	DB *sql.DB
}

// QueryContext implements db.Queryer against a *sql.DB.
func (database SQLDB) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return database.DB.QueryContext(ctx, query, args...)
}

// ExecContext implements db.Executor against a *sql.DB.
func (database SQLDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return database.DB.ExecContext(ctx, query, args...)
}

// Conn returns a single dedicated connection from the underlying pool for
// callers that require session-scoped state such as Postgres advisory locks.
func (database SQLDB) Conn(ctx context.Context) (*sql.Conn, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("postgres SQLDB requires a database handle")
	}
	return database.DB.Conn(ctx)
}

// Begin opens a transaction against the wrapped database.
func (database SQLDB) Begin(ctx context.Context) (db.Transaction, error) {
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return SQLTx{Tx: tx}, nil
}

// BeginReadOnlyRepeatableRead opens a read-only repeatable-read transaction.
func (database SQLDB) BeginReadOnlyRepeatableRead(ctx context.Context) (db.Transaction, error) {
	tx, err := database.DB.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelRepeatableRead,
		ReadOnly:  true,
	})
	if err != nil {
		return nil, err
	}
	return SQLTx{Tx: tx}, nil
}

// SQLTx adapts a *sql.Tx into the storage transaction surface.
type SQLTx struct {
	Tx *sql.Tx
}

// QueryContext implements db.Queryer against a *sql.Tx.
func (tx SQLTx) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return tx.Tx.QueryContext(ctx, query, args...)
}

// ExecContext implements db.Executor against a *sql.Tx.
func (tx SQLTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return tx.Tx.ExecContext(ctx, query, args...)
}

// Commit commits the wrapped transaction.
func (tx SQLTx) Commit() error {
	return tx.Tx.Commit()
}

// Rollback rolls back the wrapped transaction.
func (tx SQLTx) Rollback() error {
	return tx.Tx.Rollback()
}

// SQLQueryer adapts a *sql.DB into the read-only query surface.
type SQLQueryer struct {
	DB *sql.DB
}

// QueryContext implements db.Queryer against a *sql.DB.
func (q SQLQueryer) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return q.DB.QueryContext(ctx, query, args...)
}

type sqlReadStore struct {
	handle *sql.DB
}

var _ db.ReadStore = sqlReadStore{}

// NewSQLReadStore adapts an existing SQL pool to the narrow read contract.
func NewSQLReadStore(handle *sql.DB) db.ReadStore {
	if handle == nil {
		return nil
	}
	return sqlReadStore{handle: handle}
}

func (store sqlReadStore) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return store.handle.QueryContext(ctx, query, args...)
}

func (store sqlReadStore) QueryRowContext(ctx context.Context, query string, args ...any) db.Row {
	return store.handle.QueryRowContext(ctx, query, args...)
}

func (store sqlReadStore) BeginReadOnlySnapshot(ctx context.Context) (db.ReadTransaction, error) {
	tx, err := store.handle.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return sqlReadTransaction{handle: tx}, nil
}

type sqlReadTransaction struct {
	handle *sql.Tx
}

var _ db.ReadTransaction = sqlReadTransaction{}

func (tx sqlReadTransaction) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return tx.handle.QueryContext(ctx, query, args...)
}

func (tx sqlReadTransaction) QueryRowContext(ctx context.Context, query string, args ...any) db.Row {
	return tx.handle.QueryRowContext(ctx, query, args...)
}

func (tx sqlReadTransaction) Commit() error {
	return tx.handle.Commit()
}

func (tx sqlReadTransaction) Rollback() error {
	return tx.handle.Rollback()
}
