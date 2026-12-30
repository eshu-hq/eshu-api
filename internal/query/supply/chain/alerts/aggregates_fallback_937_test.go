// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package alerts

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	supplychain "github.com/eshu-hq/eshu-api/internal/query/supply/chain"
	"github.com/jackc/pgx/v5/pgconn"
)

type fallbackAlertQueryer struct {
	queries []string
	err     error
	rows    [][]any
}

func (f *fallbackAlertQueryer) QueryContext(_ context.Context, query string, _ ...any) (db.Rows, error) {
	f.queries = append(f.queries, query)
	if len(f.queries) == 1 && f.err != nil {
		return nil, f.err
	}
	return &sliceAlertRows{rows: f.rows}, nil
}

func (f *fallbackAlertQueryer) QueryRowContext(_ context.Context, _ string, _ ...any) db.Row {
	return nil
}

type sliceAlertRows struct {
	rows [][]any
	idx  int
}

func (r *sliceAlertRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}

func (r *sliceAlertRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	for i := range dest {
		switch d := dest[i].(type) {
		case *int:
			*d = row[i].(int)
		case *int64:
			*d = row[i].(int64)
		case *string:
			*d = row[i].(string)
		case *sql.NullString:
			*d = row[i].(sql.NullString)
		}
	}
	return nil
}

func (r *sliceAlertRows) Err() error   { return nil }
func (r *sliceAlertRows) Close() error { return nil }

func TestPostgresAggregateStoreFallsBackOnUndefinedReadModelTable937(t *testing.T) {
	t.Parallel()

	t.Run("count falls back on 42P01", func(t *testing.T) {
		t.Parallel()
		q := &fallbackAlertQueryer{
			err: &pgconn.PgError{Code: "42P01", Message: `relation "security_alert_reconciliations_current" does not exist`},
			rows: [][]any{
				{1, 1, 1, 1, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, int64(7)},
				{0, 1, 1, 1, sql.NullString{String: "matched", Valid: true}, sql.NullString{}, sql.NullString{}, sql.NullString{}, int64(7)},
			},
		}
		store := PostgresAggregateStore{reader: q}
		got, err := store.CountSecurityAlertReconciliations(context.Background(), supplychain.SecurityAlertReconciliationAggregateFilter{})
		if err != nil {
			t.Fatalf("CountSecurityAlertReconciliations() error = %v", err)
		}
		if len(q.queries) != 2 {
			t.Fatalf("query count = %d, want 2 (read model then fallback)", len(q.queries))
		}
		if !strings.Contains(q.queries[0], "FROM security_alert_reconciliations_current") {
			t.Fatalf("first query must target read model:\n%s", q.queries[0])
		}
		if strings.Contains(q.queries[1], "security_alert_reconciliations_current") {
			t.Fatalf("fallback query must not reference missing read model table:\n%s", q.queries[1])
		}
		if !strings.Contains(q.queries[1], "scope.scope_kind = 'security_alert'") {
			t.Fatalf("fallback query must still narrow scope_kind = 'security_alert':\n%s", q.queries[1])
		}
		if got.TotalReconciliations != 7 || got.ByReconciliationStatus["matched"] != 7 {
			t.Fatalf("got = %+v, want total=7 matched=7", got)
		}
	})

	t.Run("inventory falls back on 42P01", func(t *testing.T) {
		t.Parallel()
		q := &fallbackAlertQueryer{
			err:  &pgconn.PgError{Code: "42P01", Message: `relation "security_alert_reconciliations_current" does not exist`},
			rows: [][]any{{"github_dependabot", int64(5)}},
		}
		store := PostgresAggregateStore{reader: q}
		got, err := store.SecurityAlertReconciliationInventory(
			context.Background(),
			supplychain.SecurityAlertReconciliationAggregateFilter{},
			supplychain.SecurityAlertReconciliationInventoryByProvider,
			10,
			0,
		)
		if err != nil {
			t.Fatalf("SecurityAlertReconciliationInventory() error = %v", err)
		}
		if len(q.queries) != 2 || strings.Contains(q.queries[1], "security_alert_reconciliations_current") {
			t.Fatalf("unexpected fallback queries (count=%d)", len(q.queries))
		}
		if len(got) != 1 || got[0].Value != "github_dependabot" || got[0].Count != 5 {
			t.Fatalf("got = %+v, want [{provider github_dependabot 5}]", got)
		}
	})

	t.Run("non-42P01 error does not fallback", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("connection refused")
		q := &fallbackAlertQueryer{err: sentinel}
		store := PostgresAggregateStore{reader: q}
		_, err := store.CountSecurityAlertReconciliations(context.Background(), supplychain.SecurityAlertReconciliationAggregateFilter{})
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want wrapped %v", err, sentinel)
		}
		if len(q.queries) != 1 {
			t.Fatalf("query count = %d, want 1 (no fallback on non-42P01 error)", len(q.queries))
		}
	})

	t.Run("42P01 on unrelated table does not fallback", func(t *testing.T) {
		t.Parallel()
		unrelated := &pgconn.PgError{Code: "42P01", Message: `relation "fact_records" does not exist`}
		q := &fallbackAlertQueryer{err: unrelated}
		store := PostgresAggregateStore{reader: q}
		_, err := store.CountSecurityAlertReconciliations(context.Background(), supplychain.SecurityAlertReconciliationAggregateFilter{})
		if !errors.Is(err, unrelated) {
			t.Fatalf("err = %v, want wrapped %v", err, unrelated)
		}
		if len(q.queries) != 1 {
			t.Fatalf("query count = %d, want 1 (no fallback on unrelated 42P01)", len(q.queries))
		}
	})

	t.Run("42P01 on suffixed table name does not fallback", func(t *testing.T) {
		t.Parallel()
		suffixed := &pgconn.PgError{Code: "42P01", Message: `relation "security_alert_reconciliations_current_v2" does not exist`}
		q := &fallbackAlertQueryer{err: suffixed}
		store := PostgresAggregateStore{reader: q}
		_, err := store.CountSecurityAlertReconciliations(context.Background(), supplychain.SecurityAlertReconciliationAggregateFilter{})
		if !errors.Is(err, suffixed) {
			t.Fatalf("err = %v, want wrapped %v", err, suffixed)
		}
		if len(q.queries) != 1 {
			t.Fatalf("query count = %d, want 1 (no fallback on suffixed relation name)", len(q.queries))
		}
	})

	t.Run("count falls back on schema-qualified 42P01", func(t *testing.T) {
		t.Parallel()
		q := &fallbackAlertQueryer{
			err: &pgconn.PgError{Code: "42P01", Message: `relation "public.security_alert_reconciliations_current" does not exist`},
			rows: [][]any{
				{1, 1, 1, 1, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, int64(3)},
			},
		}
		store := PostgresAggregateStore{reader: q}
		got, err := store.CountSecurityAlertReconciliations(context.Background(), supplychain.SecurityAlertReconciliationAggregateFilter{})
		if err != nil {
			t.Fatalf("CountSecurityAlertReconciliations() error = %v", err)
		}
		if len(q.queries) != 2 || got.TotalReconciliations != 3 {
			t.Fatalf("queries=%d total=%d, want 2 and 3", len(q.queries), got.TotalReconciliations)
		}
	})

	t.Run("inventory non-42P01 error does not fallback", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("connection refused")
		q := &fallbackAlertQueryer{err: sentinel}
		store := PostgresAggregateStore{reader: q}
		_, err := store.SecurityAlertReconciliationInventory(
			context.Background(),
			supplychain.SecurityAlertReconciliationAggregateFilter{},
			supplychain.SecurityAlertReconciliationInventoryByProvider,
			10,
			0,
		)
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want wrapped %v", err, sentinel)
		}
		if len(q.queries) != 1 {
			t.Fatalf("query count = %d, want 1 (no fallback on inventory non-42P01)", len(q.queries))
		}
	})

	t.Run("inventory 42P01 on unrelated table does not fallback", func(t *testing.T) {
		t.Parallel()
		unrelated := &pgconn.PgError{Code: "42P01", Message: `relation "fact_records" does not exist`}
		q := &fallbackAlertQueryer{err: unrelated}
		store := PostgresAggregateStore{reader: q}
		_, err := store.SecurityAlertReconciliationInventory(
			context.Background(),
			supplychain.SecurityAlertReconciliationAggregateFilter{},
			supplychain.SecurityAlertReconciliationInventoryByProvider,
			10,
			0,
		)
		if !errors.Is(err, unrelated) {
			t.Fatalf("err = %v, want wrapped %v", err, unrelated)
		}
		if len(q.queries) != 1 {
			t.Fatalf("query count = %d, want 1 (no fallback on inventory unrelated 42P01)", len(q.queries))
		}
	})
}
