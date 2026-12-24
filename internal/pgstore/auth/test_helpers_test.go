// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgbootstrap"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/fake"
	"github.com/eshu-hq/eshu-api/internal/pgstore/pgutil"
)

type (
	SQLDB = pgutil.SQLDB
	SQLTx = pgutil.SQLTx
)

type fakeExecCall struct {
	query string
	args  []any
}

type fakeQueryCall struct {
	query string
	args  []any
}

type fakeResult struct{}

func (fakeResult) LastInsertId() (int64, error) { return 0, nil }
func (fakeResult) RowsAffected() (int64, error) { return 1, nil }

type rowsAffectedResult struct{ rowsAffected int64 }

func (rowsAffectedResult) LastInsertId() (int64, error) { return 0, nil }
func (r rowsAffectedResult) RowsAffected() (int64, error) {
	return r.rowsAffected, nil
}

type fakeRowsAffected struct{ n int64 }

func (fakeRowsAffected) LastInsertId() (int64, error) { return 0, nil }
func (r fakeRowsAffected) RowsAffected() (int64, error) {
	return r.n, nil
}

type queueFakeRows struct {
	rows   [][]any
	err    error
	rowErr error
	inner  *fake.Rows
}

func (r *queueFakeRows) ensure() *fake.Rows {
	if r.inner == nil {
		r.inner = &fake.Rows{Data: r.rows}
	}
	return r.inner
}

func (r *queueFakeRows) Next() bool             { return r.ensure().Next() }
func (r *queueFakeRows) Scan(dest ...any) error { return r.ensure().Scan(dest...) }
func (r *queueFakeRows) Err() error             { return r.rowErr }
func (r *queueFakeRows) Close() error           { return r.ensure().Close() }

type fakeRows struct {
	rows   [][]any
	err    error
	rowErr error
	inner  *fake.Rows
}

func (r *fakeRows) ensure() *fake.Rows {
	if r.inner == nil {
		r.inner = &fake.Rows{Data: r.rows}
	}
	return r.inner
}

func (r *fakeRows) Next() bool             { return r.ensure().Next() }
func (r *fakeRows) Scan(dest ...any) error { return r.ensure().Scan(dest...) }
func (r *fakeRows) Err() error             { return r.rowErr }
func (r *fakeRows) Close() error           { return r.ensure().Close() }

type fakeQueryer struct {
	responses []fakeRows
	queries   []string
	args      [][]any
}

func (q *fakeQueryer) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	q.queries = append(q.queries, query)
	q.args = append(q.args, args)
	if len(q.responses) == 0 {
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
	rows := q.responses[0]
	q.responses = q.responses[1:]
	if rows.err != nil {
		return nil, rows.err
	}
	return &rows, nil
}

type listQueryer struct{ *fakeQueryer }

func (listQueryer) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return fakeResult{}, nil
}

type fakeExecQueryer struct {
	mu             sync.Mutex
	execs          []fakeExecCall
	execErrors     []error
	execResults    []sql.Result
	queries        []fakeQueryCall
	queryResponses []queueFakeRows
}

func (f *fakeExecQueryer) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.execs = append(f.execs, fakeExecCall{query: query, args: args})
	if len(f.execErrors) > 0 {
		err := f.execErrors[0]
		f.execErrors = f.execErrors[1:]
		return nil, err
	}
	if len(f.execResults) > 0 {
		res := f.execResults[0]
		f.execResults = f.execResults[1:]
		return res, nil
	}
	return fakeResult{}, nil
}

func (f *fakeExecQueryer) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, fakeQueryCall{query: query, args: args})
	if len(f.queryResponses) == 0 {
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
	resp := f.queryResponses[0]
	f.queryResponses = f.queryResponses[1:]
	if resp.err != nil {
		return nil, resp.err
	}
	return &resp, nil
}

type fakeBeginnerExecQueryer struct {
	fakeExecQueryer
	beginErr   error
	commitErr  error
	committed  bool
	rolledBack bool
}

func (f *fakeBeginnerExecQueryer) Begin(context.Context) (db.Transaction, error) {
	if f.beginErr != nil {
		return nil, f.beginErr
	}
	return &fakeTransaction{owner: f}, nil
}

type fakeTransaction struct {
	owner *fakeBeginnerExecQueryer
}

func (tx *fakeTransaction) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return tx.owner.ExecContext(ctx, query, args...)
}

func (tx *fakeTransaction) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return tx.owner.QueryContext(ctx, query, args...)
}

func (tx *fakeTransaction) Commit() error {
	if tx.owner.commitErr != nil {
		return tx.owner.commitErr
	}
	tx.owner.committed = true
	return nil
}

func (tx *fakeTransaction) Rollback() error {
	tx.owner.rolledBack = true
	return nil
}

func strPtr(v string) *string { return &v }

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func fakeExecArgsContain(args []any, want string) bool {
	for _, arg := range args {
		if s, ok := arg.(string); ok && s == want {
			return true
		}
	}
	return false
}

func postgresWithDatabase(dsn, dbName string) (string, error) {
	trimmed := strings.TrimSpace(dsn)
	if strings.HasPrefix(trimmed, "postgres://") || strings.HasPrefix(trimmed, "postgresql://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", err
		}
		u.Path = "/" + dbName
		return u.String(), nil
	}
	parts := strings.Fields(trimmed)
	replaced := false
	for i, part := range parts {
		if strings.HasPrefix(part, "dbname=") {
			parts[i] = "dbname=" + dbName
			replaced = true
		}
	}
	if !replaced {
		parts = append(parts, "dbname="+dbName)
	}
	return strings.Join(parts, " "), nil
}

func disposableAdminDSN(t *testing.T, dsn string) string {
	t.Helper()
	admin, err := postgresWithDatabase(dsn, "postgres")
	if err != nil {
		t.Fatalf("derive postgres administrative DSN: %v", err)
	}
	return admin
}

func openIsolatedBootstrapSchema(t *testing.T, adminDSN, optIn, prefix string) *sql.DB {
	t.Helper()
	if strings.TrimSpace(adminDSN) == "" {
		t.Skip("PostgreSQL DSN unset")
	}
	if strings.TrimSpace(optIn) != "1" {
		t.Skip("disposable opt-in unset")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	adminDB, err := sql.Open("pgx", adminDSN)
	if err != nil {
		t.Fatalf("open admin db: %v", err)
	}
	t.Cleanup(func() { _ = adminDB.Close() })
	dbName := fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	if _, err := adminDB.ExecContext(ctx, `CREATE DATABASE "`+dbName+`"`); err != nil {
		t.Fatalf("create database %s: %v", dbName, err)
	}
	t.Cleanup(func() {
		_, _ = adminDB.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+dbName+`" WITH (FORCE)`)
	})
	targetDSN, err := postgresWithDatabase(adminDSN, dbName)
	if err != nil {
		t.Fatalf("derive target DSN: %v", err)
	}
	if _, err := pgbootstrap.Apply(ctx, pgbootstrap.Config{}, targetDSN); err != nil {
		t.Fatalf("apply bootstrap schema: %v", err)
	}
	targetDB, err := sql.Open("pgx", targetDSN)
	if err != nil {
		t.Fatalf("open target db: %v", err)
	}
	t.Cleanup(func() { _ = targetDB.Close() })
	return targetDB
}

func openIsolatedLiveDB(t *testing.T, prefix, skipMessage string) (*sql.DB, context.Context) {
	t.Helper()
	dsn := os.Getenv("ESHU_POSTGRES_DSN")
	if dsn == "" {
		t.Skip(skipMessage)
	}
	optIn := os.Getenv("ESHU_POSTGRES_DISPOSABLE")
	if optIn != "1" {
		t.Skip("set ESHU_POSTGRES_DISPOSABLE=1 to run this proof on a disposable PostgreSQL database")
	}
	database := openIsolatedBootstrapSchema(t, disposableAdminDSN(t, dsn), optIn, prefix)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	return database, ctx
}

func assertBackendWaitingOnAdvisoryLock(t *testing.T, ctx context.Context, database *sql.DB, pid int) {
	t.Helper()
	var waiting int
	row := database.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM pg_locks
WHERE pid = $1 AND locktype = 'advisory' AND NOT granted
`, pid)
	if err := row.Scan(&waiting); err != nil {
		t.Fatalf("read pg_locks for waiter backend: %v", err)
	}
	if waiting == 0 {
		t.Fatalf("pg_locks shows no ungranted advisory-lock entry for backend pid %d; want the waiter parked waiting on the per-user advisory lock", pid)
	}
}

var _ = errors.New
