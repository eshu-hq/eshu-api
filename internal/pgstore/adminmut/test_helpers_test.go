// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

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

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/pgbootstrap"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/fake"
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
	idx    int
	inner  *fake.Rows
}

func (r *fakeRows) ensure() *fake.Rows {
	if r.inner == nil {
		r.inner = &fake.Rows{Data: r.rows}
	}
	return r.inner
}

func (r *fakeRows) Next() bool {
	ok := r.ensure().Next()
	if ok {
		r.idx++
	}
	return ok
}

func (r *fakeRows) Scan(dest ...any) error {
	idx := r.idx - 1
	if idx >= 0 && idx < len(r.rows) {
		row := r.rows[idx]
		for i := range dest {
			if i >= len(row) {
				break
			}
			switch dest[i].(type) {
			case *sql.NullTime:
				switch v := row[i].(type) {
				case nil:
					row[i] = sql.NullTime{}
				case time.Time:
					row[i] = sql.NullTime{Time: v, Valid: true}
				}
			case *sql.NullString:
				switch v := row[i].(type) {
				case nil:
					row[i] = sql.NullString{}
				case string:
					row[i] = sql.NullString{String: v, Valid: true}
				}
			}
		}
	}
	return r.ensure().Scan(dest...)
}
func (r *fakeRows) Err() error   { return r.rowErr }
func (r *fakeRows) Close() error { return r.ensure().Close() }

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

type fakeExecQueryer struct {
	mu              sync.Mutex
	execs           []fakeExecCall
	execErrors      []error
	execResults     []sql.Result
	queries         []fakeQueryCall
	callOrder       []string
	recordCallOrder bool
	queryResponses  []queueFakeRows
}

func (f *fakeExecQueryer) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.recordCallOrder {
		f.callOrder = append(f.callOrder, "exec:"+query)
	}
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
	if f.recordCallOrder {
		f.callOrder = append(f.callOrder, "query:"+query)
	}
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

type fakeTransactionalDB struct {
	tx             *fakeTx
	txs            []*fakeTx
	beginCalls     int
	beginErr       error
	queries        []fakeQueryCall
	queryResponses []queueFakeRows
}

func (f *fakeTransactionalDB) Begin(context.Context) (db.Transaction, error) {
	f.beginCalls++
	if f.beginErr != nil {
		return nil, f.beginErr
	}
	if len(f.txs) > 0 {
		tx := f.txs[0]
		f.txs = f.txs[1:]
		return tx, nil
	}
	return f.tx, nil
}

func (f *fakeTransactionalDB) ExecContext(_ context.Context, _ string, _ ...any) (sql.Result, error) {
	return nil, errors.New("unexpected ExecContext on outer db")
}

func (f *fakeTransactionalDB) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	f.queries = append(f.queries, fakeQueryCall{query: query, args: args})
	if len(f.queryResponses) == 0 {
		return nil, errors.New("unexpected QueryContext on outer db")
	}
	rows := f.queryResponses[0]
	f.queryResponses = f.queryResponses[1:]
	if rows.err != nil {
		return nil, rows.err
	}
	return &rows, nil
}

type fakeTx struct {
	execs          []fakeExecCall
	queries        []fakeQueryCall
	execErrors     map[int]error
	queryResponses []queueFakeRows
	committed      bool
	rolledBack     bool
}

func (f *fakeTx) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	callIndex := len(f.execs)
	f.execs = append(f.execs, fakeExecCall{query: query, args: args})
	if err := f.execErrors[callIndex]; err != nil {
		return nil, err
	}
	return fakeResult{}, nil
}

func (f *fakeTx) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	f.queries = append(f.queries, fakeQueryCall{query: query, args: args})
	if len(f.queryResponses) == 0 {
		return nil, fmt.Errorf("unexpected tx query: %s", query)
	}
	rows := f.queryResponses[0]
	f.queryResponses = f.queryResponses[1:]
	if rows.err != nil {
		return nil, rows.err
	}
	return &rows, nil
}

func (f *fakeTx) Commit() error {
	f.committed = true
	return nil
}

func (f *fakeTx) Rollback() error {
	f.rolledBack = true
	return nil
}

func ackRequest(instance, scopeID string) TerminalFailureAckRequest {
	return TerminalFailureAckRequest{
		CollectorKind: "security_alert",
		InstanceID:    instance,
		ScopeID:       scopeID,
		Reason:        "credential revoked on purpose",
		ActorClass:    "admin_token",
		ActorIDHash:   "h1",
		CorrelationID: "corr-1",
	}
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

func openIsolatedLiveDB(t *testing.T, prefix, skipMessage string) (*sql.DB, context.Context) {
	t.Helper()
	dsn := os.Getenv("ESHU_POSTGRES_DSN")
	if dsn == "" {
		t.Skip(skipMessage)
	}
	if os.Getenv("ESHU_POSTGRES_DISPOSABLE") != "1" {
		t.Skip("set ESHU_POSTGRES_DISPOSABLE=1 to run this proof on a disposable PostgreSQL database")
	}
	adminDSN, err := postgresWithDatabase(dsn, "postgres")
	if err != nil {
		t.Fatalf("derive postgres administrative DSN: %v", err)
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
	testCtx, testCancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(testCancel)
	return targetDB, testCtx
}
