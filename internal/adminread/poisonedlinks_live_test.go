// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// TestAdminReadPoisonedLinksLiveProof is the end-to-end
// pool/reader proof for the poisoned-links lane: it builds a scratch
// database carrying the core changed_since_scope_cursor table with
// the real core column types, opens the reader store against it,
// and proves the bounded list (status gate, scope selector, forward
// keyset cursor, ordering, default limit) plus the reader-role grant
// (SELECT-only role reads; writes refuse). It runs only when the
// fixture environment sets ESHU_TEST_PG_DSN; otherwise it skips, per
// the sessionstore fixture convention.
func TestAdminReadPoisonedLinksLiveProof(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: reader-pool proof needs a live database")
	}
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()

	scratch := fmt.Sprintf("adminread_poisonedlinks_proof_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)")
	}()

	scratchDSN := withDatabase(t, base, scratch)
	schema := `
CREATE TABLE ingestion_scopes (
    scope_id TEXT PRIMARY KEY,
    scope_kind TEXT NOT NULL,
    source_key TEXT NOT NULL
);
CREATE TABLE changed_since_scope_cursor (
    scope_id TEXT PRIMARY KEY,
    state_generation_id TEXT NULL,
    state_activation_seq BIGINT NOT NULL DEFAULT 0,
    digest_version SMALLINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    attempt_activation_seq BIGINT NULL,
    attempt_count INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NULL,
    last_failure_class TEXT NULL,
    poisoned_activation_seq BIGINT NULL,
    poisoned_at TIMESTAMPTZ NULL
)`
	scratchPool, err := pgxpool.New(ctx, scratchDSN)
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	defer scratchPool.Close()
	if _, err := scratchPool.Exec(ctx, schema); err != nil {
		t.Fatalf("create cursor tables: %v", err)
	}

	seed := `
INSERT INTO ingestion_scopes (scope_id, scope_kind, source_key)
VALUES ('scope-0', 'repository', 'repo-0'),
       ('scope-1', 'repository', 'repo-1'),
       ('scope-2', 'repository', 'repo-2'),
       ('scope-3', 'repository', 'repo-3');
INSERT INTO changed_since_scope_cursor
    (scope_id, state_activation_seq, digest_version, updated_at,
     attempt_activation_seq, attempt_count, next_attempt_at,
     last_failure_class, poisoned_activation_seq, poisoned_at)
VALUES
    ('scope-0', 40, 1, '2026-03-04T04:06:07Z',
     40, 5, NULL,
     'link_timeout', 40, '2026-03-04T04:16:07Z'),
    ('scope-1', 41, 1, '2026-03-04T05:06:07Z',
     41, 3, '2026-03-04T05:16:07Z',
     'link_timeout', 41, '2026-03-04T05:26:07Z'),
    ('scope-2', 9, 1, '2026-03-04T06:06:07Z',
     9, 1, '2026-03-04T06:16:07Z',
     NULL, NULL, NULL),
    ('scope-3', 7, 1, '2026-03-04T07:06:07Z',
     NULL, 0, NULL,
     NULL, NULL, NULL)`
	if _, err := scratchPool.Exec(ctx, seed); err != nil {
		t.Fatalf("seed cursor tables: %v", err)
	}

	store, err := NewStore(ctx, Config{DSN: scratchDSN, MaxConns: 2})
	if err != nil {
		t.Fatalf("open reader store: %v", err)
	}
	defer store.Close()

	items, err := store.ListChangedSincePoisonedLinks(ctx, apilibadmin.ChangedSincePoisonedLinkFilter{})
	if err != nil {
		t.Fatalf("bounded list: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("bounded list rows = %d, want 3 (scope-3 stays healthy)", len(items))
	}
	if items[0].ScopeID != "scope-0" || items[1].ScopeID != "scope-1" || items[2].ScopeID != "scope-2" {
		t.Fatalf("bounded list order = %v, want scope_id ASC (scope-0 scope-1 scope-2)", poisonedLinkScopeIDs(items))
	}
	if items[0].Status != "poisoned" || items[0].ActivationSeq != 40 {
		t.Fatalf("scope-0 identity = %+v, want poisoned/40", items[0])
	}
	if items[2].Status != "retrying" || items[2].ActivationSeq != 9 {
		t.Fatalf("scope-2 identity = %+v, want retrying/9", items[2])
	}
	if items[2].LastFailureClass != nil || items[2].PoisonedAt != nil {
		t.Errorf("scope-2 NULLs = %+v, want nil failure class and poisoned_at", items[2])
	}
	if items[1].NextAttemptAt == nil {
		t.Errorf("scope-1 next_attempt_at is nil, want the backoff instant")
	}

	poisoned, err := store.ListChangedSincePoisonedLinks(ctx, apilibadmin.ChangedSincePoisonedLinkFilter{Status: "poisoned"})
	if err != nil {
		t.Fatalf("poisoned filter: %v", err)
	}
	if len(poisoned) != 2 || poisoned[0].ScopeID != "scope-0" || poisoned[1].ScopeID != "scope-1" {
		t.Errorf("poisoned rows = %v, want [scope-0 scope-1]", poisonedLinkScopeIDs(poisoned))
	}
	retrying, err := store.ListChangedSincePoisonedLinks(ctx, apilibadmin.ChangedSincePoisonedLinkFilter{Status: "retrying"})
	if err != nil {
		t.Fatalf("retrying filter: %v", err)
	}
	if len(retrying) != 1 || retrying[0].ScopeID != "scope-2" {
		t.Errorf("retrying rows = %v, want [scope-2]", poisonedLinkScopeIDs(retrying))
	}
	paged, err := store.ListChangedSincePoisonedLinks(ctx, apilibadmin.ChangedSincePoisonedLinkFilter{Cursor: "scope-0", Limit: 1})
	if err != nil {
		t.Fatalf("cursor page: %v", err)
	}
	if len(paged) != 1 || paged[0].ScopeID != "scope-1" {
		t.Errorf("cursor rows = %v, want [scope-1]", poisonedLinkScopeIDs(paged))
	}

	// A canceled context fails the read: the store honors the
	// caller's bound instead of running unbounded.
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := store.ListChangedSincePoisonedLinks(canceled, apilibadmin.ChangedSincePoisonedLinkFilter{}); err == nil {
		t.Error("canceled context: want the failure, got nil")
	}

	// Reader-role grant proof: a role holding only USAGE + SELECT on
	// both tables reads through the same query text, and any write
	// refuses.
	role := fmt.Sprintf("adminread_poisonedlinks_proof_reader_%d", os.Getpid())
	if _, err := scratchPool.Exec(ctx, "CREATE ROLE "+role+" WITH NOLOGIN"); err != nil {
		t.Fatalf("create proof role: %v", err)
	}
	defer func() {
		for _, cleanup := range []string{
			"REVOKE ALL ON changed_since_scope_cursor FROM " + role,
			"REVOKE ALL ON ingestion_scopes FROM " + role,
			"REVOKE ALL ON SCHEMA public FROM " + role,
			"REVOKE " + role + " FROM CURRENT_USER",
			"DROP ROLE " + role,
		} {
			if _, err := scratchPool.Exec(ctx, cleanup); err != nil {
				t.Logf("role cleanup %q: %v", cleanup, err)
			}
		}
	}()
	for _, grant := range []string{
		"GRANT USAGE ON SCHEMA public TO " + role,
		"GRANT SELECT ON changed_since_scope_cursor TO " + role,
		"GRANT SELECT ON ingestion_scopes TO " + role,
		"GRANT " + role + " TO CURRENT_USER",
	} {
		if _, err := scratchPool.Exec(ctx, grant); err != nil {
			t.Fatalf("grant %q: %v", grant, err)
		}
	}
	rolePool, err := pgxpool.New(ctx, scratchDSN)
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
	query, args := buildListChangedSincePoisonedLinksQuery(apilibadmin.ChangedSincePoisonedLinkFilter{})
	pgRows, err := conn.Query(ctx, query, args...)
	if err != nil {
		t.Fatalf("reader-role list: %v", err)
	}
	roleItems, err := scanChangedSincePoisonedLinks(pgRows)
	pgRows.Close()
	if err != nil {
		t.Fatalf("reader-role scan: %v", err)
	}
	if len(roleItems) != 3 {
		t.Errorf("reader-role rows = %d, want 3", len(roleItems))
	}
	if _, err := conn.Exec(ctx, "SET ROLE NONE"); err != nil {
		t.Fatalf("drop proof role: %v", err)
	}
	if _, err := conn.Exec(ctx, "SET ROLE "+role); err != nil {
		t.Fatalf("re-assume proof role: %v", err)
	}
	if _, err := conn.Exec(ctx, "INSERT INTO changed_since_scope_cursor (scope_id) VALUES ('scope-nope')"); err == nil {
		t.Error("reader-role write: want the refusal, got nil")
	}
	if _, err := conn.Exec(ctx, "SET ROLE NONE"); err != nil {
		t.Fatalf("release proof role: %v", err)
	}
}

func poisonedLinkScopeIDs(items []apilibadmin.ChangedSincePoisonedLink) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ScopeID)
	}
	return ids
}
