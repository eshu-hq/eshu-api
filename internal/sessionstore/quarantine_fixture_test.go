// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package sessionstore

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

	"github.com/jackc/pgx/v5/pgconn"
)

// quarantineDBPrefix is the database-name prefix the in-SQL guard
// requires (eshu-hq/eshu-api#482 Q1).
const quarantineDBPrefix = "eshu_api_n2_quarantine_"

// n2RolePattern matches every cluster-global role N2/N5 create.
const n2RolePattern = `eshu\_api\_session\_%`

// quarantineCluster is an admin handle on the throwaway cluster named
// by ESHU_API_N2_QUARANTINE_PG_DSN.
type quarantineCluster struct {
	admin *sql.DB
	base  *url.URL
}

// newQuarantineCluster opens the fixture cluster or skips the test.
// Its cleanup, registered first so it runs last, drops only the N2
// roles that did not exist before the test: roles are cluster-global
// and outlive every scratch database.
func newQuarantineCluster(t *testing.T) *quarantineCluster {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv(quarantineDSNEnv))
	if dsn == "" {
		t.Skip(quarantineDSNEnv + " unset: fixture-PostgreSQL scenarios need a throwaway cluster")
	}
	base, err := url.Parse(dsn)
	if err != nil || (base.Scheme != "postgres" && base.Scheme != "postgresql") {
		t.Fatalf("%s is not a URL DSN: %v", quarantineDSNEnv, err)
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open fixture cluster: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := admin.PingContext(ctx); err != nil {
		_ = admin.Close()
		t.Fatalf("ping fixture cluster: %v", err)
	}
	before := map[string]bool{}
	for _, r := range splitList(queryText(t, admin, `SELECT coalesce(string_agg(rolname, ',' ORDER BY rolname), '') FROM pg_roles WHERE rolname LIKE $1`, n2RolePattern)) {
		before[r] = true
	}
	t.Cleanup(func() {
		defer admin.Close()
		for _, r := range []string{"eshu_api_session_purge", "eshu_api_session_ro", "eshu_api_session_rw"} {
			if !before[r] {
				_, _ = admin.Exec(`DROP ROLE IF EXISTS "` + r + `"`)
			}
		}
	})
	return &quarantineCluster{admin: admin, base: base}
}

// database creates a fresh scratch database named prefix plus a
// unique suffix and returns a pool on it. The database is created
// from template0 so no template object leaks in, and it is dropped
// WITH (FORCE) when the test ends.
func (c *quarantineCluster) database(t *testing.T, prefix string) *sql.DB {
	t.Helper()
	name := fmt.Sprintf("%s%d_%d", prefix, os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := c.admin.Exec(`CREATE DATABASE "` + name + `" TEMPLATE template0`); err != nil {
		t.Fatalf("create scratch database %s: %v", name, err)
	}
	u := *c.base
	u.Path = "/" + name
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatalf("open scratch database %s: %v", name, err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = c.admin.Exec(`DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping scratch database %s: %v", name, err)
	}
	return db
}

// quarantineDB returns a pool on a fresh quarantine-named database
// with the N2/N5 migrations applied twice, or skips when
// ESHU_API_N2_QUARANTINE_PG_DSN is unset.
func quarantineDB(t *testing.T) *sql.DB {
	t.Helper()
	db := newQuarantineCluster(t).database(t, quarantineDBPrefix)
	applyMigrations(t, db)
	return db
}

// queryText runs a single-text-column query.
func queryText(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	var out string
	if err := db.QueryRow(query, args...).Scan(&out); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return out
}

func splitList(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// n2Footprint fingerprints everything N2/N5 can create or change:
// user relations and their columns, ACLs on relations and the public
// schema, default ACLs, N2 roles and their settings.
func n2Footprint(t *testing.T, db *sql.DB) string {
	t.Helper()
	const userRels = `FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
	 WHERE n.nspname <> 'information_schema' AND left(n.nspname, 3) <> 'pg_'`
	parts := []string{
		queryText(t, db, `SELECT coalesce(string_agg(n.nspname || '.' || c.relname || '/' || c.relkind::text || '=' || coalesce(c.relacl::text, ''), ',' ORDER BY 1), '') `+userRels),
		queryText(t, db, `SELECT coalesce(string_agg(c.oid::regclass::text || '.' || a.attname, ',' ORDER BY 1), '') `+
			`FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid = a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace `+
			`WHERE n.nspname <> 'information_schema' AND left(n.nspname, 3) <> 'pg_' AND a.attnum > 0 AND NOT a.attisdropped`),
		queryText(t, db, `SELECT coalesce(nspacl::text, '') FROM pg_catalog.pg_namespace WHERE nspname = 'public'`),
		queryText(t, db, `SELECT coalesce(string_agg(defaclacl::text, ',' ORDER BY 1), '') FROM pg_catalog.pg_default_acl`),
		queryText(t, db, `SELECT coalesce(string_agg(rolname, ',' ORDER BY rolname), '') FROM pg_roles WHERE rolname LIKE $1`, n2RolePattern),
		queryText(t, db, `SELECT coalesce(string_agg(r.rolname || ':' || array_to_string(s.setconfig, ';'), ',' ORDER BY 1), '') `+
			`FROM pg_db_role_setting s JOIN pg_roles r ON r.oid = s.setrole WHERE r.rolname LIKE $1`, n2RolePattern),
	}
	return strings.Join(parts, "\n")
}

// TestFixture_QuarantineRefuses proves the in-SQL guard against a
// real PostgreSQL: every N2/N5 file refuses with SQLSTATE 55000 on a
// wrongly named database and on any database holding a table or
// browser_sessions column N2 does not own, and leaves no table,
// index, column, role, role setting or grant behind. A pristine
// quarantine-named database is the positive control. It runs only
// when ESHU_API_N2_QUARANTINE_PG_DSN is set; otherwise it skips.
func TestFixture_QuarantineRefuses(t *testing.T) {
	c := newQuarantineCluster(t)
	files := migrationFiles(t)
	cases := []struct {
		name   string
		prefix string
		seed   string
	}{
		{name: "wrong-name database", prefix: "eshu_api_n2_wrongname_"},
		{
			name: "core identity_users table", prefix: quarantineDBPrefix,
			seed: `CREATE TABLE identity_users (user_id TEXT PRIMARY KEY)`,
		},
		{
			name: "core-shaped browser_sessions", prefix: quarantineDBPrefix,
			seed: `CREATE TABLE browser_sessions (session_hash TEXT PRIMARY KEY, subject_id_hash TEXT NOT NULL, role_ids TEXT[] NOT NULL DEFAULT '{}')`,
		},
		{
			name: "foreign table outside public", prefix: quarantineDBPrefix,
			seed: `CREATE SCHEMA core_shadow; CREATE TABLE core_shadow.browser_sessions (session_hash TEXT PRIMARY KEY)`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := c.database(t, tc.prefix)
			if tc.seed != "" {
				if _, err := db.Exec(tc.seed); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			before := n2Footprint(t, db)
			for _, f := range files {
				assertRefused(t, db, f)
			}
			if after := n2Footprint(t, db); after != before {
				t.Fatalf("refused migrations changed the database:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
	t.Run("pristine quarantine database applies", func(t *testing.T) {
		db := c.database(t, quarantineDBPrefix)
		applyMigrations(t, db)
		got := n2Footprint(t, db)
		for _, want := range []string{"public.browser_sessions_subject_idx", "public.login_states_expires_at_idx", "eshu_api_session_rw", "eshu_api_session_purge"} {
			if !strings.Contains(got, want) {
				t.Fatalf("pristine apply must create %s; footprint:\n%s", want, got)
			}
		}
	})
}

// assertRefused applies one migration on a dedicated connection and
// requires the guard's SQLSTATE 55000 refusal. The explicit BEGIN
// leaves the session in an aborted transaction, so the connection
// rolls back before it returns to the pool.
func assertRefused(t *testing.T, db *sql.DB, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("dedicated conn: %v", err)
	}
	defer conn.Close()
	_, execErr := conn.ExecContext(ctx, string(raw))
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatalf("rollback after %s: %v", path, err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(execErr, &pgErr) {
		t.Fatalf("%s must be refused by the quarantine guard, got err=%v", path, execErr)
	}
	if pgErr.Code != "55000" || !strings.Contains(pgErr.Message, "#482") {
		t.Fatalf("%s refused with %s %q, want 55000 naming #482", path, pgErr.Code, pgErr.Message)
	}
}
