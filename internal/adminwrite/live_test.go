// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestAdminWriteLiveProof runs the pool against a real PostgreSQL. It
// proves a non-superuser login role connects through Open and a superuser
// DSN is refused with ErrSuperuser. It runs only when ESHU_TEST_PG_DSN
// names a superuser DSN; otherwise it skips, per the repo fixture
// convention.
func TestAdminWriteLiveProof(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: writer-pool proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()

	role := fmt.Sprintf("adminwrite_live_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" LOGIN NOSUPERUSER PASSWORD 'livepw'"); err != nil {
		t.Fatalf("create role: %v", err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP ROLE IF EXISTS "+role) }()

	t.Run("non-superuser login connects", func(t *testing.T) {
		db := liveDB(t, withUser(t, base, role, "livepw"))
		var user string
		var recovering bool
		if err := db.QueryRowContext(ctx, "SELECT current_user, pg_is_in_recovery()").Scan(&user, &recovering); err != nil {
			t.Fatalf("query through pool: %v", err)
		}
		if user != role || recovering {
			t.Fatalf("user=%q recovering=%v", user, recovering)
		}
	})

	t.Run("superuser DSN is refused", func(t *testing.T) {
		db := liveDB(t, base)
		_, err := db.Conn(ctx)
		if !errors.Is(err, ErrSuperuser) {
			t.Fatalf("err = %v, want ErrSuperuser", err)
		}
		var ce *ConnectError
		if !errors.As(err, &ce) || ce.Reason() != ReasonSuperuser {
			t.Fatalf("ConnectError = %+v", ce)
		}
	})
}

// liveDB opens a one-operation writer pool for dsn through the public API.
func liveDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	cfg, err := LoadConfig(envMap(map[string]string{Replay.DSNEnv(): dsn}), []Operation{Replay})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	db, _ := pools.DB(Replay)
	return db
}

func withUser(t *testing.T, base, user, pass string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse base DSN: %v", err)
	}
	u.User = url.UserPassword(user, pass)
	return u.String()
}
