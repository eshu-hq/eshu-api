// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package auth

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	query "github.com/eshu-hq/eshu-api/internal/authhttp"
	pgstatus "github.com/eshu-hq/eshu-api/internal/pgstore/auth"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// disableNotFoundResult reports zero rows affected, so the store's
// identity_users existence check misses.
type disableNotFoundResult struct{}

func (disableNotFoundResult) LastInsertId() (int64, error) { return 0, nil }
func (disableNotFoundResult) RowsAffected() (int64, error) { return 0, nil }

// disableNotFoundDB is the smallest transactional fake that drives
// DisableLocalIdentityUser down its not-found branch.
type disableNotFoundDB struct{}

func (disableNotFoundDB) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return disableNotFoundResult{}, nil
}

func (disableNotFoundDB) QueryContext(context.Context, string, ...any) (db.Rows, error) {
	return nil, errors.New("unexpected query")
}

func (f disableNotFoundDB) Begin(context.Context) (db.Transaction, error) {
	return disableNotFoundTx{f}, nil
}

type disableNotFoundTx struct{ disableNotFoundDB }

func (disableNotFoundTx) Commit() error   { return nil }
func (disableNotFoundTx) Rollback() error { return nil }

// TestDisableLocalIdentityUserTranslatesNotFound proves the adapter maps
// the storage not-found sentinel to the query-layer sentinel the disable
// handler answers 404 from (eshu-hq/eshu#13594).
func TestDisableLocalIdentityUserTranslatesNotFound(t *testing.T) {
	t.Parallel()

	adapter := &corePostgresLocalIdentityAdapter{store: pgstatus.NewIdentitySubjectStore(disableNotFoundDB{})}
	err := adapter.DisableLocalIdentityUser(context.Background(), query.LocalIdentityDisableUser{
		UserID:     "user_missing",
		DisabledAt: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
	})
	if !errors.Is(err, query.ErrLocalIdentityUserNotFound) {
		t.Fatalf("DisableLocalIdentityUser() error = %v, want query.ErrLocalIdentityUserNotFound", err)
	}
	if errors.Is(err, pgstatus.ErrLocalIdentityUserNotFound) {
		t.Fatalf("DisableLocalIdentityUser() error = %v, want the storage sentinel translated away", err)
	}
}
