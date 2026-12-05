// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func randomHexSuffix(t *testing.T) string {
	t.Helper()
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return hex.EncodeToString(buf[:])
}

func dsnWithDatabase(t *testing.T, baseDSN, dbName string) string {
	t.Helper()
	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatalf("url.Parse base DSN: %v", err)
	}
	u.Path = "/" + dbName
	return u.String()
}

func dsnWithCredentials(t *testing.T, baseDSN, user, password string) string {
	t.Helper()
	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatalf("url.Parse DSN: %v", err)
	}
	u.User = url.UserPassword(user, password)
	return u.String()
}

func createScratchSearchDB(t *testing.T, baseDSN string) (adminDB *sql.DB, scratchDSN string) {
	t.Helper()
	adminRoot, err := sql.Open("pgx", baseDSN)
	if err != nil {
		t.Fatalf("sql.Open admin root: %v", err)
	}
	t.Cleanup(func() { _ = adminRoot.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dbName := "searchread_live_" + randomHexSuffix(t)
	if _, err := adminRoot.ExecContext(ctx, fmt.Sprintf(`CREATE DATABASE "%s"`, dbName)); err != nil {
		t.Fatalf("CREATE DATABASE %s: %v", dbName, err)
	}
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanCancel()
		_, _ = adminRoot.ExecContext(cleanCtx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, dbName)
		_, _ = adminRoot.ExecContext(cleanCtx, fmt.Sprintf(`DROP DATABASE IF EXISTS "%s"`, dbName))
	})

	scratchDSN = dsnWithDatabase(t, baseDSN, dbName)
	adminDB, err = sql.Open("pgx", scratchDSN)
	if err != nil {
		t.Fatalf("sql.Open scratch DB: %v", err)
	}
	t.Cleanup(func() { _ = adminDB.Close() })
	applySearchTablesDDL(t, ctx, adminDB)
	return adminDB, scratchDSN
}

func applySearchTablesDDL(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	ddl := `
REVOKE ALL ON SCHEMA public FROM PUBLIC;

CREATE TABLE ingestion_scopes (
    scope_id TEXT PRIMARY KEY,
    scope_kind TEXT NOT NULL,
    observed_at TIMESTAMPTZ NOT NULL,
    active_generation_id TEXT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE TABLE scope_generations (
    generation_id TEXT PRIMARY KEY,
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE
);

CREATE TABLE fact_records (
    fact_id TEXT PRIMARY KEY,
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
    fact_kind TEXT NOT NULL,
    source_system TEXT NOT NULL,
    observed_at TIMESTAMPTZ NOT NULL,
    is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE TABLE eshu_search_index_documents (
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
    document_id TEXT NOT NULL,
    repo_id TEXT NOT NULL,
    source_kind TEXT NOT NULL,
    document JSONB NOT NULL,
    document_length INTEGER NOT NULL,
    PRIMARY KEY (scope_id, generation_id, document_id)
);

CREATE TABLE eshu_search_index_terms (
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
    document_id TEXT NOT NULL,
    term_key TEXT NOT NULL,
    term TEXT NOT NULL,
    term_frequency INTEGER NOT NULL
) PARTITION BY HASH (scope_id);

CREATE TABLE eshu_search_index_stats (
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
    document_count INTEGER NOT NULL,
    average_document_length DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (scope_id, generation_id)
);

CREATE TABLE search_vector_build_materialization (
    provider_profile_id TEXT NOT NULL,
    source_class TEXT NOT NULL,
    embedding_model_id TEXT NOT NULL,
    vector_index_version TEXT NOT NULL,
    materialized_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (provider_profile_id, source_class, embedding_model_id, vector_index_version)
);

CREATE TABLE eshu_search_document_projection_state (
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
    projection_revision BIGINT NOT NULL,
    state TEXT NOT NULL,
    document_count BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (scope_id, generation_id)
);

CREATE TABLE eshu_search_vector_scope_state (
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
    provider_profile_id TEXT NOT NULL,
    source_class TEXT NOT NULL,
    embedding_model_id TEXT NOT NULL,
    vector_index_version TEXT NOT NULL,
    projection_revision BIGINT NOT NULL,
    build_fence BIGINT NOT NULL,
    state TEXT NOT NULL,
    PRIMARY KEY (scope_id, generation_id, provider_profile_id, source_class, embedding_model_id, vector_index_version)
);

CREATE TABLE eshu_search_vector_metadata (
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
    document_id TEXT NOT NULL,
    provider_profile_id TEXT NOT NULL DEFAULT 'local',
    source_class TEXT NOT NULL DEFAULT 'search_documents',
    embedding_model_id TEXT NOT NULL,
    embedding_dimensions INTEGER NOT NULL,
    embedding_content_hash TEXT NOT NULL,
    vector_index_version TEXT NOT NULL,
    build_state TEXT NOT NULL,
    failure_class TEXT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    last_success_at TIMESTAMPTZ NULL,
    PRIMARY KEY (scope_id, generation_id, document_id, provider_profile_id, source_class, embedding_model_id, vector_index_version)
);

CREATE TABLE eshu_search_vector_values (
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES scope_generations(generation_id) ON DELETE CASCADE,
    document_id TEXT NOT NULL,
    provider_profile_id TEXT NOT NULL DEFAULT 'local',
    source_class TEXT NOT NULL DEFAULT 'search_documents',
    embedding_model_id TEXT NOT NULL,
    embedding_dimensions INTEGER NOT NULL,
    embedding_content_hash TEXT NOT NULL,
    vector_index_version TEXT NOT NULL,
    vector_values DOUBLE PRECISION[] NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (scope_id, generation_id, document_id, provider_profile_id, source_class, embedding_model_id, vector_index_version)
);`
	if _, err := db.ExecContext(ctx, ddl); err != nil {
		t.Fatalf("apply search DDL: %v", err)
	}
	var b strings.Builder
	for i := range 64 {
		fmt.Fprintf(&b, "CREATE TABLE eshu_search_index_terms_p%02d PARTITION OF eshu_search_index_terms FOR VALUES WITH (MODULUS 64, REMAINDER %d);\n", i, i)
	}
	if _, err := db.ExecContext(ctx, b.String()); err != nil {
		t.Fatalf("create 64 partitions: %v", err)
	}
}

func createTestRole(t *testing.T, ctx context.Context, adminDB *sql.DB, role, password, opts string) {
	t.Helper()
	stmt := fmt.Sprintf(`CREATE ROLE "%s" WITH LOGIN PASSWORD '%s' %s`, role, password, opts)
	if _, err := adminDB.ExecContext(ctx, stmt); err != nil {
		t.Fatalf("create role %s: %v", role, err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = adminDB.ExecContext(c, fmt.Sprintf(`REASSIGN OWNED BY "%s" TO CURRENT_USER`, role))
		_, _ = adminDB.ExecContext(c, fmt.Sprintf(`DROP OWNED BY "%s"`, role))
		_, _ = adminDB.ExecContext(c, fmt.Sprintf(`DROP ROLE IF EXISTS "%s"`, role))
	})
}

func grantAllCensus(t *testing.T, ctx context.Context, adminDB *sql.DB, role string) {
	t.Helper()
	for _, g := range Grants() {
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("Statement(%s): %v", g.Table, err)
		}
		if _, err := adminDB.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("exec grant %q: %v", stmt, err)
		}
	}
}
