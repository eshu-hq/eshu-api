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
	"github.com/jackc/pgx/v5/pgconn"
)

// TestAdminWriteLiveProof runs the pool against a real PostgreSQL. It
// proves a non-superuser login role connects through Open, every session
// runs with search_path=public over a role default and a DSN value in any
// key case, a mixed-case options key fails closed, and a
// superuser DSN is refused with ErrSuperuser. It runs only when ESHU_TEST_PG_DSN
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
	login := withUser(t, base, role, "livepw")

	t.Run("non-superuser login connects", func(t *testing.T) {
		db := liveDB(t, login)
		var user string
		var recovering bool
		if err := db.QueryRowContext(ctx, "SELECT current_user, pg_is_in_recovery()").Scan(&user, &recovering); err != nil {
			t.Fatalf("query through pool: %v", err)
		}
		if user != role || recovering {
			t.Fatalf("user=%q recovering=%v", user, recovering)
		}
	})

	t.Run("search_path is public through the pool", func(t *testing.T) {
		if got := showSearchPath(ctx, t, liveDB(t, login)); got != "public" {
			t.Fatalf("search_path = %q, want public", got)
		}
	})

	t.Run("role default search_path is overridden", func(t *testing.T) {
		if _, err := admin.Exec(ctx, "ALTER ROLE "+role+" SET search_path = adminwrite_live_other"); err != nil {
			t.Fatalf("alter role: %v", err)
		}
		raw, err := pgx.Connect(ctx, login)
		if err != nil {
			t.Fatalf("raw connect: %v", err)
		}
		defer func() { _ = raw.Close(ctx) }()
		var rawPath string
		if err := raw.QueryRow(ctx, "SHOW search_path").Scan(&rawPath); err != nil {
			t.Fatalf("raw show: %v", err)
		}
		if rawPath != "adminwrite_live_other" {
			t.Fatalf("positive control: raw search_path = %q, want the role default", rawPath)
		}
		if got := showSearchPath(ctx, t, liveDB(t, login)); got != "public" {
			t.Fatalf("pool search_path = %q, want public over the role default", got)
		}
	})

	// pgx sends every startup parameter in map order and the server folds
	// parameter names, so a differently cased DSN key that survived beside
	// the forced one would win on some connections and lose on others.
	// Each pair runs on freshPools new pools, so a per-connection flip is
	// caught.
	t.Run("DSN search_path is overridden", func(t *testing.T) {
		const freshPools = 40
		for pair, want := range map[string]string{
			"search_path=adminwrite_live_dsn":                "adminwrite_live_dsn",
			"SEARCH_PATH=adminwrite_live_upper":              "adminwrite_live_upper",
			"Search_Path=adminwrite_live_mixed":              "adminwrite_live_mixed",
			"options=-c%20search_path%3Dadminwrite_live_opt": "adminwrite_live_opt",
		} {
			dsn := withQuery(login, pair)
			raw, err := pgx.Connect(ctx, dsn)
			if err != nil {
				t.Fatalf("%s: raw connect: %v", pair, err)
			}
			var rawPath string
			err = raw.QueryRow(ctx, "SHOW search_path").Scan(&rawPath)
			_ = raw.Close(ctx)
			if err != nil || rawPath != want {
				t.Errorf("%s: positive control: raw search_path = %q (%v), want %q", pair, rawPath, err, want)
			}
			seen := map[string]int{}
			for range freshPools {
				seen[freshPoolSearchPath(ctx, t, dsn)]++
			}
			if seen["public"] != freshPools {
				t.Errorf("%s: search_path over %d fresh pools = %v, want public every time", pair, freshPools, seen)
			}
		}
	})

	// The server matches the options startup parameter by exact name, so
	// a differently cased options key is an unknown setting and the
	// connect fails. It cannot carry a search_path into a session.
	t.Run("mixed-case options key fails closed", func(t *testing.T) {
		for _, key := range []string{"Options", "OPTIONS"} {
			db := liveDB(t, withQuery(login, key+"=-c%20search_path%3Dadminwrite_live_opt"))
			c, err := db.Conn(ctx)
			if err == nil {
				_ = c.Close()
				t.Fatalf("%s: connect succeeded, want a refused startup", key)
			}
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42704" {
				t.Fatalf("%s: err = %v, want SQLSTATE 42704", key, err)
			}
			var ce *ConnectError
			if !errors.As(err, &ce) || ce.Reason() != ReasonUnavailable {
				t.Fatalf("%s: ConnectError = %+v, want reason %s", key, ce, ReasonUnavailable)
			}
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

// freshPoolSearchPath opens a new writer pool for dsn, reads the session
// search_path of its first connection, and closes the pool, so a long
// loop never holds more than one server connection.
func freshPoolSearchPath(ctx context.Context, t *testing.T, dsn string) string {
	t.Helper()
	cfg, err := LoadConfig(envMap(map[string]string{Replay.DSNEnv(): dsn}), []Operation{Replay})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pools.Close() }()
	db, _ := pools.DB(Replay)
	return showSearchPath(ctx, t, db)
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

// withQuery appends one pre-encoded query pair to dsn. It does not use
// url.Values.Encode: that writes a space as "+", which the server then
// reads as part of the options parameter name.
func withQuery(dsn, pair string) string {
	if strings.Contains(dsn, "?") {
		return dsn + "&" + pair
	}
	return dsn + "?" + pair
}

// showSearchPath reports the session search_path of a fresh pooled
// connection.
func showSearchPath(ctx context.Context, t *testing.T, db *sql.DB) string {
	t.Helper()
	var path string
	if err := db.QueryRowContext(ctx, "SHOW search_path").Scan(&path); err != nil {
		t.Fatalf("show search_path through pool: %v", err)
	}
	return path
}
