// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entityread

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

func TestEntityReadLive(t *testing.T) {
	baseDSN := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if baseDSN == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: entityread live proof needs local PostgreSQL")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	admin, err := sql.Open("pgx", baseDSN)
	if err != nil {
		t.Fatalf("open admin db: %v", err)
	}
	defer func() { _ = admin.Close() }()

	suffix := liveRandomHex(t, 6)
	scratchName := fmt.Sprintf("entityread_live_%d_%s", os.Getpid(), suffix)
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+scratchName); err != nil {
		t.Fatalf("create scratch db: %v", err)
	}
	defer func() {
		_, _ = admin.ExecContext(context.Background(),
			"SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()",
			scratchName)
		_, _ = admin.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+scratchName)
	}()

	scratchDSN := repointDatabase(t, baseDSN, scratchName)
	scratchPool, err := sql.Open("pgx", scratchDSN)
	if err != nil {
		t.Fatalf("open scratch db: %v", err)
	}
	defer func() { _ = scratchPool.Close() }()

	if _, err := scratchPool.ExecContext(ctx, liveSchemaDDL); err != nil {
		t.Fatalf("create census schema: %v", err)
	}

	roleName := fmt.Sprintf("entity_live_%d_%s", os.Getpid(), suffix)
	rolePass := "livepw_" + liveRandomHex(t, 8)
	if _, err := admin.ExecContext(ctx, fmt.Sprintf("CREATE ROLE %s WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '%s'", roleName, rolePass)); err != nil {
		t.Fatalf("create reader role: %v", err)
	}
	defer func() {
		_, _ = scratchPool.ExecContext(context.Background(), "REVOKE ALL PRIVILEGES ON ALL FUNCTIONS IN SCHEMA public FROM "+roleName)
		_, _ = scratchPool.ExecContext(context.Background(), "REVOKE ALL PRIVILEGES ON ALL TABLES IN SCHEMA public FROM "+roleName)
		_, _ = scratchPool.ExecContext(context.Background(), "REVOKE ALL PRIVILEGES ON SCHEMA public FROM "+roleName)
		_, _ = admin.ExecContext(context.Background(), "DROP ROLE IF EXISTS "+roleName)
	}()

	if _, err := scratchPool.ExecContext(ctx, "REVOKE ALL ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatalf("revoke public schema from PUBLIC: %v", err)
	}
	if _, err := scratchPool.ExecContext(ctx, "REVOKE EXECUTE ON ALL FUNCTIONS IN SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatalf("revoke public function execute from PUBLIC: %v", err)
	}
	grantAll := func() {
		t.Helper()
		for _, g := range Grants() {
			stmt, err := g.Statement(roleName)
			if err != nil {
				t.Fatalf("render grant %+v: %v", g, err)
			}
			if _, err := scratchPool.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("exec %q: %v", stmt, err)
			}
		}
	}
	grantAll()

	// 0. Superuser DSN is refused at connect through Open().
	superCfg, err := LoadConfig(func(k string) string {
		if k == DSNEnv {
			return scratchDSN
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig(superuser): %v", err)
	}
	superPool, err := Open(superCfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open(superuser): %v", err)
	}
	defer func() { _ = superPool.Close() }()
	if _, err := Probe(ctx, superPool); err == nil {
		t.Fatal("Probe with superuser DSN succeeded, want refusal")
	}

	roleDSN := repointUser(t, scratchDSN, roleName, rolePass)
	cfg, err := LoadConfig(func(k string) string {
		if k == DSNEnv {
			return roleDSN
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pool, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pool.Close() }()

	// 1. All 22 columns + 2 functions compatible.
	rep, err := Probe(ctx, pool)
	if err != nil {
		t.Fatalf("Probe compatible: %v", err)
	}
	if rep.Verdict != VerdictCompatible || len(rep.Missing) != 0 {
		t.Fatalf("compatible probe = %+v, want compatible/empty", rep)
	}

	// 2. Least-privilege negative proof: ungranted columns and unrelated tables fail 42501.
	for _, stmt := range []string{
		"SELECT content FROM public.content_files LIMIT 1",
		"SELECT content_lower FROM public.content_files LIMIT 1",
		"SELECT version FROM public.eshu_schema_migrations LIMIT 1",
		"SELECT id FROM public.facts LIMIT 1",
	} {
		if _, err := pool.ExecContext(ctx, stmt); err == nil {
			t.Fatalf("least-privilege query %q succeeded, want 42501", stmt)
		} else {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				t.Fatalf("query %q err = %v, want SQLSTATE 42501", stmt, err)
			}
		}
	}

	// 3. Every one of the 22 columns individually revoked -> VerdictIncompatible naming it.
	for _, g := range Grants() {
		if g.Kind != "table" {
			continue
		}
		for _, col := range g.Columns {
			revoke := fmt.Sprintf("REVOKE SELECT (%s) ON public.%s FROM %s", col, g.Table, roleName)
			if _, err := scratchPool.ExecContext(ctx, revoke); err != nil {
				t.Fatalf("%s: %v", revoke, err)
			}
			rep, err := Probe(ctx, pool)
			if err != nil {
				t.Fatalf("Probe without %s.%s: %v", g.Table, col, err)
			}
			want := g.Table + "." + col
			if rep.Verdict != VerdictIncompatible || !slices.Equal(rep.Missing, []string{want}) {
				t.Fatalf("Probe without %s = %+v, want incompatible [%s]", want, rep, want)
			}
			grant := fmt.Sprintf("GRANT SELECT (%s) ON public.%s TO %s", col, g.Table, roleName)
			if _, err := scratchPool.ExecContext(ctx, grant); err != nil {
				t.Fatalf("%s: %v", grant, err)
			}
		}
	}

	// 4. Every census function individually revoked -> VerdictIncompatible naming it.
	for _, fn := range censusFunctions() {
		if _, err := scratchPool.ExecContext(ctx, "REVOKE EXECUTE ON FUNCTION public."+fn+" FROM "+roleName); err != nil {
			t.Fatalf("revoke fn %s: %v", fn, err)
		}
		rep, err := Probe(ctx, pool)
		if err != nil {
			t.Fatalf("Probe without fn %s: %v", fn, err)
		}
		want := "function " + fn
		if rep.Verdict != VerdictIncompatible || !slices.Equal(rep.Missing, []string{want}) {
			t.Fatalf("Probe without %s = %+v, want incompatible [%s]", fn, rep, want)
		}
		if _, err := scratchPool.ExecContext(ctx, "GRANT EXECUTE ON FUNCTION public."+fn+" TO "+roleName); err != nil {
			t.Fatalf("grant fn %s: %v", fn, err)
		}
	}

	// 5. Missing schema USAGE -> VerdictIncompatible naming schema public.
	if _, err := scratchPool.ExecContext(ctx, "REVOKE USAGE ON SCHEMA public FROM "+roleName); err != nil {
		t.Fatalf("revoke usage: %v", err)
	}
	rep, err = Probe(ctx, pool)
	if err != nil {
		t.Fatalf("Probe without schema USAGE: %v", err)
	}
	if rep.Verdict != VerdictIncompatible || !slices.Contains(rep.Missing, "schema public") {
		t.Fatalf("Probe without USAGE = %+v, want incompatible with schema public", rep)
	}
	grantAll()

	// 6. Non-jsonb metadata -> VerdictIncompatible.
	if _, err := scratchPool.ExecContext(ctx, "ALTER TABLE public.content_entities ALTER COLUMN metadata TYPE text USING metadata::text"); err != nil {
		t.Fatalf("alter metadata: %v", err)
	}
	rep, err = Probe(ctx, pool)
	if err != nil {
		t.Fatalf("Probe non-jsonb metadata: %v", err)
	}
	if rep.Verdict != VerdictIncompatible || !slices.Equal(rep.Missing, []string{"content_entities.metadata"}) {
		t.Fatalf("Probe non-jsonb metadata = %+v, want incompatible [content_entities.metadata]", rep)
	}

	// 7. Absent census table -> VerdictAbsent.
	if _, err := scratchPool.ExecContext(ctx, "DROP TABLE public.content_substring_index_state"); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	rep, err = Probe(ctx, pool)
	if err != nil {
		t.Fatalf("Probe absent table: %v", err)
	}
	if rep.Verdict != VerdictAbsent || !slices.Contains(rep.Missing, "table content_substring_index_state") {
		t.Fatalf("Probe absent table = %+v, want absent naming content_substring_index_state", rep)
	}

	_ = adminwrite.ErrNotPrimary
}

const liveSchemaDDL = `
CREATE TABLE public.eshu_schema_migrations (
    version INTEGER PRIMARY KEY
);
CREATE TABLE public.facts (
    id BIGSERIAL PRIMARY KEY,
    fact_id TEXT NOT NULL
);
CREATE TABLE public.ingestion_scopes (
    scope_id TEXT NOT NULL,
    scope_kind TEXT NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.content_files (
    repo_id TEXT NOT NULL,
    relative_path TEXT NOT NULL,
    commit_sha TEXT NULL,
    content TEXT NOT NULL DEFAULT '',
    content_lower TEXT NOT NULL DEFAULT '',
    content_hash TEXT NOT NULL DEFAULT '',
    line_count INTEGER NOT NULL DEFAULT 0,
    language TEXT NULL,
    artifact_type TEXT NULL
);
CREATE TABLE public.content_entities (
    entity_id TEXT NOT NULL,
    repo_id TEXT NOT NULL,
    relative_path TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_name TEXT NOT NULL,
    start_line INTEGER NOT NULL DEFAULT 0,
    end_line INTEGER NOT NULL DEFAULT 0,
    language TEXT NULL,
    source_cache TEXT NOT NULL DEFAULT '',
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.content_substring_index_state (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    state TEXT NOT NULL DEFAULT 'ready'
);
CREATE FUNCTION public.eshu_content_substring_indexes_valid() RETURNS BOOLEAN
LANGUAGE sql STABLE AS $$ SELECT TRUE $$;
CREATE FUNCTION public.eshu_require_content_substring_indexes_ready() RETURNS BOOLEAN
LANGUAGE sql STABLE AS $$ SELECT TRUE $$;
`

func liveRandomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func repointDatabase(t *testing.T, dsn, database string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("fixture DSN is not a postgres URL: %v", err)
	}
	u.Path = "/" + database
	return u.String()
}

func repointUser(t *testing.T, dsn, user, pass string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(user, pass)
	return u.String()
}
