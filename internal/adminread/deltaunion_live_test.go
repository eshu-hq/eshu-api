// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// deltaUnionLiveSchema is the core column shape of the two tables the
// ACTIVE read touches (eshu migrations 002 and 003 plus the 148 and
// 210 additive columns), with the two indexes the statements lean on.
// Foreign keys to ingestion_scopes are omitted: the read never joins
// it.
const deltaUnionLiveSchema = `
CREATE TABLE scope_generations (
    generation_id TEXT PRIMARY KEY,
    scope_id TEXT NOT NULL,
    trigger_kind TEXT NOT NULL DEFAULT 'sync',
    source_commit_sha TEXT NULL,
    is_delta BOOLEAN NOT NULL DEFAULT false,
    observed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ingested_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL,
    activated_at TIMESTAMPTZ NULL,
    delta_baseline_commit_sha TEXT NULL,
    delta_union_base_commit_sha TEXT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX scope_generations_scope_idx ON scope_generations (scope_id, status, ingested_at DESC);
CREATE TABLE fact_records (
    fact_id TEXT PRIMARY KEY,
    scope_id TEXT NOT NULL,
    generation_id TEXT NOT NULL,
    fact_kind TEXT NOT NULL,
    stable_fact_key TEXT NOT NULL,
    source_system TEXT NOT NULL DEFAULT 'git',
    source_fact_key TEXT NOT NULL DEFAULT '',
    source_uri TEXT NULL,
    observed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ingested_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX fact_records_scope_generation_idx ON fact_records (scope_id, generation_id, fact_kind, observed_at DESC)`

// deltaUnionLiveSeed stages one delta-active scope over its base full
// generation, one full-active scope, and one fact with no repo_id.
const deltaUnionLiveSeed = `
INSERT INTO scope_generations (generation_id, scope_id, source_commit_sha, is_delta, ingested_at, status, activated_at, delta_baseline_commit_sha) VALUES
    ('g-base', 's1', 'c-base', false, '2026-03-01T00:00:00Z', 'superseded', '2026-03-01T00:00:01Z', NULL),
    ('g-delta', 's1', 'c-head', true, '2026-03-02T00:00:00Z', 'active', '2026-03-02T00:00:01Z', 'c-base'),
    ('g-full', 's2', 'c-two', false, '2026-03-02T00:00:00Z', 'active', '2026-03-02T00:00:01Z', NULL);
INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_uri, is_tombstone, payload) VALUES
    ('f1', 's1', 'g-base', 'file', 'file:a.go', 'secret://uri', false, '{"repo_id":"repo-1","relative_path":"a.go"}'),
    ('f2', 's1', 'g-base', 'content_entity', 'fn:a', NULL, false, '{"repo_id":"repo-1","relative_path":"a.go","entity_type":"Function"}'),
    ('f3', 's1', 'g-delta', 'file', 'file:b.go', NULL, false, '{"repo_id":"repo-1","relative_path":"b.go"}'),
    ('f4', 's1', 'g-delta', 'repository', 'repo:1', NULL, false, '{"repo_id":"repo-1","delta_generation":"true","delta_relative_paths":["b.go"],"delta_deleted_relative_paths":["c.go"]}'),
    ('f5', 's2', 'g-full', 'content', 'content:z', NULL, true, '{"repo_id":"repo-2","content_path":"z.md"}'),
    ('f6', 's2', 'g-full', 'file', 'file:orphan', NULL, false, '{"relative_path":"orphan.go"}')`

// deltaUnionReaderGrants renders the delta-union slice of the
// cohesive read census (pgpools.ReadGrants, #889): schema USAGE plus
// column-level SELECT on the two tables the ACTIVE read touches. The
// column list, not the SQL text, is the grant boundary the 42501 matrix
// below proves.
func deltaUnionReaderGrants(t *testing.T, role string) []string {
	t.Helper()

	grants := []coreserve.AdminMutationGrant{
		{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
		{
			Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
			Columns: []string{"activated_at", "delta_baseline_commit_sha", "delta_union_base_commit_sha", "generation_id", "ingested_at", "is_delta", "scope_id", "source_commit_sha", "status"},
		},
		{
			Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
			Columns: []string{"fact_kind", "generation_id", "is_tombstone", "payload", "scope_id", "stable_fact_key"},
		},
	}
	rendered := make([]string, 0, len(grants))
	for _, g := range grants {
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	return rendered
}

// connPool adapts one role-assumed connection to the Pool seam, so the
// production read runs under the reader grant.
type connPool struct{ conn *pgxpool.Conn }

func (p connPool) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	return p.conn.Query(ctx, sql, args...)
}

func (p connPool) Close() {}

// TestAdminReadDeltaUnionLiveProof runs the four core statements and
// the primary probe against a scratch database under a role holding
// only the census grant: the full read succeeds with core flow parity,
// an ungranted fact_records column is denied, writes are denied, and a
// canceled context fails the read. It runs only when ESHU_TEST_PG_DSN
// is set.
func TestAdminReadDeltaUnionLiveProof(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: delta-union reader proof needs a live database")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()
	scratch := fmt.Sprintf("adminread_deltaunion_proof_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)") }()

	scratchPool, err := pgxpool.New(ctx, withDatabase(t, base, scratch))
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	defer scratchPool.Close()
	for _, stmt := range []string{deltaUnionLiveSchema, deltaUnionLiveSeed} {
		if _, err := scratchPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("stage scratch tables: %v", err)
		}
	}
	role := fmt.Sprintf("adminread_deltaunion_reader_%d", os.Getpid())
	if _, err := scratchPool.Exec(ctx, "CREATE ROLE "+role+" WITH NOLOGIN"); err != nil {
		t.Fatalf("create proof role: %v", err)
	}
	defer func() {
		for _, cleanup := range []string{
			"REVOKE ALL ON fact_records FROM " + role,
			"REVOKE ALL ON scope_generations FROM " + role,
			"REVOKE ALL ON SCHEMA public FROM " + role,
			"REVOKE " + role + " FROM CURRENT_USER",
			"DROP ROLE " + role,
		} {
			if _, err := scratchPool.Exec(ctx, cleanup); err != nil {
				t.Logf("role cleanup %q: %v", cleanup, err)
			}
		}
	}()
	for _, grant := range append(deltaUnionReaderGrants(t, role), "GRANT "+role+" TO CURRENT_USER") {
		if _, err := scratchPool.Exec(ctx, grant); err != nil {
			t.Fatalf("grant %q: %v", grant, err)
		}
	}
	// The role session lives on its own pool, closed before the role
	// cleanup runs: a connection released back to scratchPool with SET
	// ROLE still active would run the REVOKE/DROP cleanup as the role and
	// leak the cluster-wide role.
	rolePool, err := pgxpool.New(ctx, withDatabase(t, base, scratch))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	defer rolePool.Close()
	conn, err := rolePool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire role conn: %v", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SET ROLE "+role); err != nil {
		t.Fatalf("assume proof role: %v", err)
	}
	store := NewStoreFromPool(connPool{conn: conn})

	snap, err := store.ReadDeltaUnionActive(ctx, []string{"s1", "s2", "unknown"})
	if err != nil {
		t.Fatalf("reader-role ACTIVE read: %v", err)
	}
	gotKeys := map[string]string{}
	for _, row := range snap.Rows {
		gotKeys[row.StableKey] = row.GenerationID + "/" + row.RepoID + "/" + row.Path
	}
	wantKeys := map[string]string{
		"file:a.go": "g-base/repo-1/a.go", "fn:a": "g-base/repo-1/a.go",
		"file:b.go": "g-delta/repo-1/b.go", "repo:1": "g-delta/repo-1/",
		"content:z": "g-full/repo-2/z.md",
	}
	if !reflect.DeepEqual(gotKeys, wantKeys) {
		t.Errorf("rows = %v, want %v (orphan without repo_id dropped)", gotKeys, wantKeys)
	}
	wantDelta := apilibadmin.DeltaUnionDeltaPaths{BaselineCommit: "c-base", Changed: []string{"b.go"}, Deleted: []string{"c.go"}}
	if !reflect.DeepEqual(snap.Deltas, map[string]apilibadmin.DeltaUnionDeltaPaths{"s1": wantDelta}) {
		t.Errorf("deltas = %#v", snap.Deltas)
	}

	// An ungranted column and any write refuse with 42501 under the
	// same role: the column grant is the boundary, not the SQL text.
	// The whole-row and whole-JSONB reads refuse even though the role
	// holds the neighboring columns.
	for _, denied := range []string{
		"SELECT source_uri FROM fact_records LIMIT 1",
		"SELECT payload FROM scope_generations LIMIT 1",
		"SELECT * FROM fact_records LIMIT 1",
		"UPDATE fact_records SET is_tombstone = true",
		"INSERT INTO scope_generations (generation_id, scope_id, ingested_at, status) VALUES ('x', 'x', now(), 'pending')",
	} {
		_, err := conn.Exec(ctx, denied)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%q: err = %v, want insufficient_privilege (42501)", denied, err)
		}
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := store.ReadDeltaUnionActive(canceled, []string{"s1"}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled read: err = %v, want context.Canceled preserved", err)
	}
}
