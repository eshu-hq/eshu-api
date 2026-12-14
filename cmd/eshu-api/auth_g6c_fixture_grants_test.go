// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// authG6cGrantLine parses one GRANT of authG6cProviderReadGrants.
var authG6cGrantLine = regexp.MustCompile(`GRANT SELECT \(([^)]*)\)\s+ON (\w+) TO`)

// authG6cRouteSQL is the pinned SQL the provider_read role must run: the
// three route queries and the env-only SAML synthesis lookup the list
// route runs when ESHU_SAML_PROVIDERS_JSON names a provider, byte for byte
// the named constants of core internal/storage/postgres (file and const
// recorded per entry; TestAuthG6cRouteSQLMatchesPinnedModule re-reads the
// pinned module and fails on any drift), each with its bind values.
var authG6cRouteSQL = []struct {
	name, file, constName, sql string
	args                       []any
}{
	{"list", "identity_provider_config_reads.go", "selectProviderConfigsQuery", `
SELECT
    c.provider_config_id,
    c.tenant_id,
    c.provider_kind,
    c.status,
    c.active_revision_id,
    c.created_at,
    c.updated_at,
    r.sealed_secret,
    r.configuration,
    c.display_label,
    c.brand_preset
FROM identity_provider_configs c
LEFT JOIN identity_provider_config_revisions r
    ON r.provider_config_id = c.provider_config_id AND r.revision_id = c.active_revision_id
WHERE c.tenant_id = $1 AND c.tombstoned_at IS NULL
ORDER BY c.provider_config_id ASC
LIMIT $2 OFFSET $3
`, []any{"t-active", 100, 0}},
	{"detail", "identity_provider_config_reads.go", "selectProviderConfigDetailQuery", `
SELECT
    c.provider_config_id,
    c.tenant_id,
    c.provider_kind,
    c.status,
    c.active_revision_id,
    c.created_at,
    c.updated_at,
    r.sealed_secret,
    r.configuration,
    c.display_label,
    c.brand_preset
FROM identity_provider_configs c
LEFT JOIN identity_provider_config_revisions r
    ON r.provider_config_id = c.provider_config_id AND r.revision_id = c.active_revision_id
WHERE c.provider_config_id = $1 AND c.tenant_id = $2 AND c.tombstoned_at IS NULL
`, []any{"pc-act", "t-active"}},
	{"revisions", "identity_provider_config_reads.go", "selectProviderConfigRevisionsQuery", `
SELECT
    r.revision_id,
    r.status,
    (r.sealed_secret IS NOT NULL) AS has_secret,
    r.created_at,
    r.activated_at,
    r.superseded_at
FROM identity_provider_config_revisions r
JOIN identity_provider_configs c ON c.provider_config_id = r.provider_config_id
WHERE r.provider_config_id = $1 AND c.tenant_id = $2 AND c.tombstoned_at IS NULL
ORDER BY r.created_at DESC, r.revision_id ASC
LIMIT $3 OFFSET $4
`, []any{"pc-act", "t-active", 100, 0}},
	{"saml_synthesis", "identity_saml_sql.go", "selectActiveSAMLProviderConfigQuery", `
SELECT pc.provider_config_id
FROM identity_provider_configs pc
JOIN tenants t
    ON t.tenant_id = pc.tenant_id
WHERE pc.provider_config_id = $1
  AND pc.provider_kind = 'external_saml'
  AND pc.status = 'active'
  AND pc.tombstoned_at IS NULL
  AND t.status = 'active'
  AND t.tombstoned_at IS NULL
LIMIT 1
`, []any{"pc-act"}},
}

// TestAuthG6cRouteSQLMatchesPinnedModule proves every statement the
// negative-grants fixture runs under the provider_read role is byte for
// byte the pinned library constant: a library bump that changes a column
// the G6c routes select turns this red instead of leaving the census grant
// silently short. It needs no database.
func TestAuthG6cRouteSQLMatchesPinnedModule(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("go list the pinned library module: %v", err)
	}
	dir := filepath.Join(strings.TrimSpace(string(out)), "internal", "storage", "postgres")
	for _, q := range authG6cRouteSQL {
		src, err := os.ReadFile(filepath.Join(dir, q.file))
		if err != nil {
			t.Fatalf("read %s: %v", q.file, err)
		}
		if !strings.Contains(string(src), "const "+q.constName+" = `"+q.sql+"`") {
			t.Errorf("route SQL %s is not byte-identical to %s in the pinned %s", q.name, q.constName, q.file)
		}
	}
}

// g6cRoleDB opens the provider_read role's own connection.
func g6cRoleDB(t *testing.T, f *g6cFixture) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", f.providerReadDSN)
	if err != nil {
		t.Fatalf("open provider_read role: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// assertDenied requires stmt to fail with permission denied (42501).
func assertDenied(t *testing.T, db *sql.DB, stmt string) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), stmt)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("%q = %v, want permission denied (42501)", stmt, err)
	}
}

// TestFixture_AuthG6cNegativeGrants pins least privilege on the
// provider_read role: every granted column is readable and every pinned
// route statement runs (so the grant text is live and sufficient), the
// SAML synthesis lookup is refused without the tenants line (the recorded
// deviation from the ruling's list is needed), and every statement outside
// the grants is refused with 42501: each hash, handle, and dedup column of
// the granted tables, a non-granted table (governance_audit_events, the
// session, credential, and token tables), and SELECT *. The role is a
// member of no role.
func TestFixture_AuthG6cNegativeGrants(t *testing.T) {
	f := newG6cFixture(t)
	db := g6cRoleDB(t, f)
	ctx := context.Background()
	grants := authG6cGrantLine.FindAllStringSubmatch(authG6cProviderReadGrants, -1)
	if len(grants) != len(authG6cGrantedTables) {
		t.Fatalf("grant lines = %d, want %d tables", len(grants), len(authG6cGrantedTables))
	}
	for _, g := range grants {
		cols := strings.Join(strings.Fields(g[1]), " ")
		if _, err := db.ExecContext(ctx, fmt.Sprintf("SELECT %s FROM %s LIMIT 1", cols, g[2])); err != nil {
			t.Errorf("granted read of %s (%s) = %v, want allowed", g[2], cols, err)
		}
	}
	for _, q := range authG6cRouteSQL {
		rows, err := db.QueryContext(ctx, q.sql, q.args...)
		if err != nil {
			t.Errorf("route SQL %s under the role = %v, want allowed", q.name, err)
			continue
		}
		_ = rows.Close()
	}
	// The deviation control: without SELECT on tenants the SAML synthesis
	// lookup is refused, so the ruling's two-table list alone is short.
	mustExec(t, f.owner, "REVOKE SELECT (tenant_id, status, tombstoned_at) ON tenants FROM "+f.providerReadRole)
	_, err := db.ExecContext(ctx, authG6cRouteSQL[3].sql, authG6cRouteSQL[3].args...)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("SAML synthesis without the tenants grant = %v, want permission denied", err)
	}
	mustExec(t, f.owner, fmt.Sprintf("GRANT SELECT (tenant_id, status, tombstoned_at) ON tenants TO %s", f.providerReadRole))
	refused := []string{
		"SELECT * FROM identity_provider_configs",
		"SELECT * FROM identity_provider_config_revisions",
		"SELECT * FROM tenants",
		"SELECT event_id FROM governance_audit_events",
		"SELECT session_hash FROM browser_sessions",
		"SELECT token_hash FROM identity_token_metadata",
		"SELECT password_hash FROM identity_local_credentials",
		"SELECT secret_credential_handle FROM identity_mfa_factors",
		"SELECT sealed_credential FROM identity_bootstrap_credentials",
		"SELECT workspace_id FROM workspaces",
		"SELECT user_id FROM identity_users",
		"SELECT external_group_hash FROM identity_provider_group_role_mappings",
	}
	for table, cols := range authG6cSecretColumns {
		for _, col := range cols {
			refused = append(refused, fmt.Sprintf("SELECT %s FROM %s", col, table))
		}
	}
	for _, stmt := range refused {
		assertDenied(t, db, stmt)
	}
	var memberships int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member
WHERE r.rolname = $1`, f.providerReadRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("provider_read role is a member of %d roles, want none", memberships)
	}
}

// TestFixture_AuthG6cCannotWrite pins that the provider_read role writes
// nothing: INSERT, UPDATE, DELETE, and TRUNCATE on every table of the
// schema (the granted tables and every other one) are refused with 42501,
// and the catalog shows no INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES,
// or TRIGGER privilege for it at table or column level.
func TestFixture_AuthG6cCannotWrite(t *testing.T) {
	f := newG6cFixture(t)
	db := g6cRoleDB(t, f)
	ctx := context.Background()
	rows, err := f.owner.QueryContext(ctx, `SELECT c.relname, a.attname FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN LATERAL (SELECT attname FROM pg_attribute WHERE attrelid = c.oid AND attnum > 0 AND NOT attisdropped ORDER BY attnum LIMIT 1) a ON true
WHERE n.nspname = 'public' AND c.relkind = 'r' ORDER BY c.relname`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	type table struct{ name, col string }
	var tables []table
	for rows.Next() {
		var tb table
		if err := rows.Scan(&tb.name, &tb.col); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		tables = append(tables, tb)
	}
	_ = rows.Close()
	seen := map[string]bool{}
	for _, tb := range tables {
		seen[tb.name] = true
	}
	for _, name := range authG6cGrantedTables {
		if !seen[name] {
			t.Fatalf("granted table %s is not in the fixture schema", name)
		}
	}
	if len(tables) < 20 {
		t.Fatalf("fixture schema has %d tables, want the pinned core identity schema", len(tables))
	}
	for _, tb := range tables {
		for _, stmt := range []string{
			fmt.Sprintf("INSERT INTO %s (%s) VALUES (NULL)", tb.name, tb.col),
			fmt.Sprintf("UPDATE %s SET %s = %s", tb.name, tb.col, tb.col),
			"DELETE FROM " + tb.name,
			"TRUNCATE " + tb.name,
		} {
			assertDenied(t, db, stmt)
		}
	}
	var tablePrivs, columnPrivs int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.role_table_grants
WHERE grantee = $1 AND privilege_type <> 'SELECT'`, f.providerReadRole).Scan(&tablePrivs); err != nil {
		t.Fatalf("read table grants: %v", err)
	}
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.column_privileges
WHERE grantee = $1 AND privilege_type <> 'SELECT'`, f.providerReadRole).Scan(&columnPrivs); err != nil {
		t.Fatalf("read column grants: %v", err)
	}
	if tablePrivs != 0 || columnPrivs != 0 {
		t.Fatalf("provider_read role holds %d table and %d column non-SELECT privileges, want none", tablePrivs, columnPrivs)
	}
}
