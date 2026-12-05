// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package compareread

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

// TestCompareReaderLive proves the dest-owned probe and the
// 1-table / 8-column grant manifest against a real PostgreSQL server:
// a login role holding ONLY Grants() opens through Open(), probes
// VerdictCompatible (without eshu_schema_migrations), runs both
// ListStatement and GetFileStatement cleanly, is refused on the
// ungranted content_lower column and on writes, probes
// VerdictIncompatible naming "schema public" when schema USAGE is
// revoked (OID-based PG 18 probe, no SQL permission error), probes
// VerdictIncompatible when one column SELECT is revoked, and probes
// VerdictAbsent when content_files is dropped. Registered in
// .github/workflows/ci.yml's live-postgres job.
func TestCompareReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: compare reader proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()

	suffix := randomHex(t, 4)
	scratchDB := fmt.Sprintf("compareread_live_%d_%s", os.Getpid(), suffix)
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
CREATE TABLE public.content_files (
    repo_id TEXT NOT NULL,
    relative_path TEXT NOT NULL,
    commit_sha TEXT NULL,
    content TEXT NOT NULL,
    content_lower TEXT NULL,
    content_hash TEXT NOT NULL,
    line_count INTEGER NOT NULL,
    language TEXT NULL,
    indexed_at TIMESTAMPTZ NOT NULL,
    artifact_type TEXT NULL,
    PRIMARY KEY (repo_id, relative_path)
);`
	if _, err := scratchPool.Exec(ctx, schema); err != nil {
		t.Fatalf("create census table: %v", err)
	}
	const seed = `
INSERT INTO public.content_files (
    repo_id, relative_path, commit_sha, content, content_lower,
    content_hash, line_count, language, indexed_at, artifact_type
) VALUES (
    'repo-live', 'deploy/orders/staging.yaml', 'abc123',
    'environment: staging\nhost: orders.staging.example.com\n',
    'environment: staging\nhost: orders.staging.example.com\n',
    'hash-1', 2, 'yaml', NOW(), 'config'
);`
	if _, err := scratchPool.Exec(ctx, seed); err != nil {
		t.Fatalf("seed census table: %v", err)
	}

	roleName := fmt.Sprintf("compare_live_%d_%s", os.Getpid(), suffix)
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

	// 2. Real ListStatement and GetFileStatement run cleanly as the least-privilege role.
	const listStmt = `
SELECT repo_id, relative_path, coalesce(commit_sha, ''),
       '', content_hash, line_count, coalesce(language, ''),
       coalesce(artifact_type, '')
FROM content_files
WHERE repo_id = $1
ORDER BY relative_path
LIMIT $2`
	var repoID, relPath, commitSHA, emptyContent, contentHash, lang, artType string
	var lineCount int
	if err := pool.QueryRowContext(ctx, listStmt, "repo-live", 10).Scan(
		&repoID, &relPath, &commitSHA, &emptyContent, &contentHash, &lineCount, &lang, &artType,
	); err != nil {
		t.Fatalf("least-privilege ListStatement failed: %v", err)
	}
	if repoID != "repo-live" || relPath != "deploy/orders/staging.yaml" || emptyContent != "" {
		t.Errorf("ListStatement returned (%q, %q, %q), want repo-live / deploy/orders/staging.yaml / empty", repoID, relPath, emptyContent)
	}

	const getStmt = `
SELECT repo_id, relative_path, coalesce(commit_sha, ''),
       content, content_hash, line_count, coalesce(language, ''),
       coalesce(artifact_type, '')
FROM content_files
WHERE repo_id = $1 AND relative_path = $2`
	var content string
	if err := pool.QueryRowContext(ctx, getStmt, "repo-live", "deploy/orders/staging.yaml").Scan(
		&repoID, &relPath, &commitSHA, &content, &contentHash, &lineCount, &lang, &artType,
	); err != nil {
		t.Fatalf("least-privilege GetFileStatement failed: %v", err)
	}
	if !strings.Contains(content, "staging") {
		t.Errorf("GetFileStatement content = %q, want staging", content)
	}

	// 3. Ungranted content_lower column and writes must be refused.
	var ungranted string
	if err := pool.QueryRowContext(ctx, "SELECT content_lower FROM content_files LIMIT 1").Scan(&ungranted); err == nil {
		t.Error("least-privilege role SELECT content_lower succeeded, want permission refusal")
	}
	if _, err := pool.ExecContext(ctx, "DELETE FROM content_files WHERE repo_id = 'repo-live'"); err == nil {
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
	if _, err := scratchPool.Exec(ctx, "REVOKE SELECT (content) ON public.content_files FROM "+roleName); err != nil {
		t.Fatalf("revoke content column: %v", err)
	}
	report, err = Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"content_files.content"}) {
		t.Fatalf("Probe(revoked column) = (%+v, %v), want incompatible missing content_files.content", report, err)
	}

	// 6. Dropping content_files makes Probe return VerdictAbsent.
	if _, err := scratchPool.Exec(ctx, "DROP TABLE public.content_files"); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	report, err = Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictAbsent || !slices.Contains(report.Missing, "table content_files") {
		t.Fatalf("Probe(dropped table) = (%+v, %v), want absent with table content_files", report, err)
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
