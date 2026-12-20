// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeownersread

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestCodeownersReaderLive proves the dest-owned probe and the
// 3-table / 13-column grant manifest against a real PostgreSQL
// server: a login role holding ONLY Grants() opens through Open(),
// probes VerdictCompatible (without eshu_schema_migrations), reads
// active correlation rows through ListServiceCatalogCorrelationsQuery,
// refuses writes, probes VerdictIncompatible naming "schema public"
// when schema USAGE is revoked (OID-based PG 18 probe, no SQL
// permission error), probes VerdictIncompatible when one column SELECT
// is revoked, and probes VerdictAbsent when a census table is dropped.
// Registered in .github/workflows/ci.yml's live-postgres job.
func TestCodeownersReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: codeowners reader proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()

	suffix := randomHex(t, 4)
	scratchDB := fmt.Sprintf("codeownersread_live_%d_%s", os.Getpid(), suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratchDB); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+scratchDB+" WITH (FORCE)")
	}()

	scratchDSN := repointDatabase(t, base, scratchDB)
	scratchPool, err := pgxpool.New(ctx, scratchDSN)
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	defer scratchPool.Close()

	const schema = `
CREATE TABLE public.ingestion_scopes (
    scope_id TEXT PRIMARY KEY,
    scope_kind TEXT NOT NULL DEFAULT 'repository',
    collector_kind TEXT NOT NULL DEFAULT 'git',
    active_generation_id TEXT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.scope_generations (
    generation_id TEXT PRIMARY KEY,
    scope_id TEXT NOT NULL,
    status TEXT NOT NULL
);
CREATE TABLE public.fact_records (
    fact_id TEXT PRIMARY KEY,
    scope_id TEXT NOT NULL,
    generation_id TEXT NOT NULL,
    fact_kind TEXT NOT NULL,
    domain_family TEXT NOT NULL DEFAULT 'reducer_derived',
    source_system TEXT NOT NULL DEFAULT 'git',
    source_uri TEXT NOT NULL DEFAULT '',
    observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    payload JSONB NOT NULL,
    is_tombstone BOOLEAN NOT NULL DEFAULT FALSE
);`
	if _, err := scratchPool.Exec(ctx, schema); err != nil {
		t.Fatalf("create census tables: %v", err)
	}
	const seed = `
INSERT INTO public.ingestion_scopes (scope_id, scope_kind, active_generation_id, payload) VALUES (
    'scope-a', 'repository', 'gen-a', '{"repo_id":"repo-a","name":"repo-a","repo_slug":"org/repo-a"}'::jsonb
);
INSERT INTO public.scope_generations (generation_id, scope_id, status) VALUES ('gen-a', 'scope-a', 'active');
INSERT INTO public.fact_records (fact_id, scope_id, generation_id, fact_kind, payload, is_tombstone) VALUES (
    'corr-1', 'scope-a', 'gen-a', 'reducer_service_catalog_correlation',
    '{"repository_id":"repo-a","owner_ref":"team-platform","outcome":"exact","candidate_repository_ids":["repo-a"]}'::jsonb,
    FALSE
);`
	if _, err := scratchPool.Exec(ctx, seed); err != nil {
		t.Fatalf("seed census tables: %v", err)
	}

	roleName := fmt.Sprintf("codeowners_live_%d_%s", os.Getpid(), suffix)
	rolePass := "livepw_" + randomHex(t, 8)
	if _, err := admin.Exec(ctx, fmt.Sprintf("CREATE ROLE %s WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '%s'", roleName, rolePass)); err != nil {
		t.Fatalf("create reader role: %v", err)
	}
	defer func() {
		_, _ = scratchPool.Exec(context.Background(), "REVOKE ALL PRIVILEGES ON ALL TABLES IN SCHEMA public FROM "+roleName)
		_, _ = scratchPool.Exec(context.Background(), "REVOKE ALL PRIVILEGES ON SCHEMA public FROM "+roleName)
		_, _ = admin.Exec(context.Background(), "DROP ROLE IF EXISTS "+roleName)
	}()

	if _, err := scratchPool.Exec(ctx, "REVOKE ALL ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatalf("revoke public schema from PUBLIC: %v", err)
	}
	for _, g := range Grants() {
		stmt, err := g.Statement(roleName)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		if _, err := scratchPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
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

	// 1. Compatible probe without eshu_schema_migrations.
	report, err := Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("Probe(least-privilege) = (%+v, %v), want compatible", report, err)
	}

	// 2. Hand-copied equivalent of ListServiceCatalogCorrelationsQuery over the
	// same 11 columns runs cleanly as the least-privilege role.
	const liveSelect = `
SELECT fact.fact_id, fact.payload
FROM fact_records AS fact
JOIN ingestion_scopes AS scope
  ON scope.scope_id = fact.scope_id
 AND scope.active_generation_id = fact.generation_id
JOIN scope_generations AS generation
  ON generation.scope_id = fact.scope_id
 AND generation.generation_id = fact.generation_id
WHERE fact.fact_kind = $1
  AND fact.domain_family = 'reducer_derived'
  AND fact.is_tombstone = FALSE
  AND generation.status = 'active'
  AND (fact.payload->>'repository_id' = $2 OR fact.payload->'candidate_repository_ids' ? $2)
ORDER BY fact.fact_id ASC
LIMIT 10`
	var factID string
	var payload []byte
	if err := pool.QueryRowContext(ctx, liveSelect, "reducer_service_catalog_correlation", "repo-a").Scan(&factID, &payload); err != nil {
		t.Fatalf("least-privilege SELECT failed: %v", err)
	}
	if factID != "corr-1" || !strings.Contains(string(payload), "team-platform") {
		t.Errorf("SELECT returned (%q, %q), want corr-1 / team-platform", factID, string(payload))
	}

	// 2b. ContentReader.ListRepositories equivalent over ingestion_scopes
	// (payload, scope_id, scope_kind) runs cleanly as the least-privilege role.
	const liveCatalogSelect = `
SELECT coalesce(payload->>'repo_id', payload->>'id', scope_id) AS id,
       coalesce(payload->>'repo_slug', '') AS repo_slug
FROM ingestion_scopes
WHERE scope_kind = 'repository'
ORDER BY id`
	var repoID, repoSlug string
	if err := pool.QueryRowContext(ctx, liveCatalogSelect).Scan(&repoID, &repoSlug); err != nil {
		t.Fatalf("least-privilege repository catalog SELECT failed: %v", err)
	}
	if repoID != "repo-a" || repoSlug != "org/repo-a" {
		t.Errorf("catalog SELECT returned (%q, %q), want (repo-a, org/repo-a)", repoID, repoSlug)
	}

	// 3. Writes must be refused.
	if _, err := pool.ExecContext(ctx, "DELETE FROM fact_records WHERE fact_id = 'corr-1'"); err == nil {
		t.Error("least-privilege role DELETE succeeded, want permission refusal")
	}

	// 4. Revoking schema USAGE makes Probe return VerdictIncompatible
	// naming "schema public" (never a PG 18 SQL permission error).
	if _, err := scratchPool.Exec(ctx, "REVOKE USAGE ON SCHEMA public FROM "+roleName); err != nil {
		t.Fatalf("revoke schema usage: %v", err)
	}
	report, err = Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"schema public"}) {
		t.Fatalf("Probe(revoked schema USAGE) = (%+v, %v), want incompatible missing schema public", report, err)
	}
	if _, err := scratchPool.Exec(ctx, "GRANT USAGE ON SCHEMA public TO "+roleName); err != nil {
		t.Fatalf("restore schema usage: %v", err)
	}

	// 5. Revoking one column privilege makes Probe return VerdictIncompatible.
	if _, err := scratchPool.Exec(ctx, "REVOKE SELECT (payload) ON public.fact_records FROM "+roleName); err != nil {
		t.Fatalf("revoke payload column: %v", err)
	}
	report, err = Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"fact_records.payload"}) {
		t.Fatalf("Probe(revoked column) = (%+v, %v), want incompatible missing fact_records.payload", report, err)
	}

	// 6. Dropping a census table makes Probe return VerdictAbsent.
	if _, err := scratchPool.Exec(ctx, "DROP TABLE public.scope_generations"); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	report, err = Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictAbsent || !slices.Contains(report.Missing, "table scope_generations") {
		t.Fatalf("Probe(dropped table) = (%+v, %v), want absent with table scope_generations", report, err)
	}
}

func randomHex(t *testing.T, n int) string {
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
