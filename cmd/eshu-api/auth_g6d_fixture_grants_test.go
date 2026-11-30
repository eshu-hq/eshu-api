// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// authG6dGrantLine parses one census column GRANT of
// authG6dProviderProbeGrants.
var authG6dGrantLine = regexp.MustCompile(`GRANT (INSERT|UPDATE|SELECT) \(([^)]*)\)\s+ON\s+(\w+)\s+TO`)

// The four statements the G6d routes run on the provider_probe pool,
// verbatim from the pinned core module, so every privilege rule is proved
// on the library's own SQL text.
const (
	// g6dMaterialQuery: core storage/postgres/identity_provider_config_reads.go:92-102
	// (the connection-test material, sealed_secret included).
	g6dMaterialQuery = `
SELECT
    c.provider_kind,
    r.revision_id,
    r.sealed_secret,
    r.configuration
FROM identity_provider_configs c
JOIN identity_provider_config_revisions r
    ON r.provider_config_id = c.provider_config_id AND r.revision_id = c.active_revision_id
WHERE c.provider_config_id = $1 AND c.tenant_id = $2 AND c.tombstoned_at IS NULL
`
	// g6dDetailQuery: identity_provider_config_reads.go:29-44 (enable's
	// login-readiness read).
	g6dDetailQuery = `
SELECT
    c.provider_config_id,
    c.tenant_id,
    c.provider_kind,
    c.status,
    c.active_revision_id,
    c.created_at,
    c.updated_at,
    r.sealed_secret,
    r.configuration
FROM identity_provider_configs c
LEFT JOIN identity_provider_config_revisions r
    ON r.provider_config_id = c.provider_config_id AND r.revision_id = c.active_revision_id
WHERE c.provider_config_id = $1 AND c.tenant_id = $2 AND c.tombstoned_at IS NULL
`
	// g6dLockQuery: identity_provider_config_writes_sql.go:96-101 (enable's
	// row lock).
	g6dLockQuery = `
SELECT provider_config_id, provider_kind, status, active_revision_id
FROM identity_provider_configs
WHERE provider_config_id = $1 AND tenant_id = $2 AND tombstoned_at IS NULL
FOR UPDATE
`
	// g6dSetStatusQuery: identity_provider_config_writes_sql.go:137-143
	// (enable's status flip).
	g6dSetStatusQuery = `
UPDATE identity_provider_configs
SET status = $3,
    updated_at = $4
WHERE provider_config_id = $1 AND tenant_id = $2 AND tombstoned_at IS NULL
RETURNING status
`
)

// g6dStatementResults runs the four G6d statements on db, the two writes
// inside a rolled-back transaction, and returns each one's error by name.
func g6dStatementResults(t *testing.T, db *sql.DB) map[string]error {
	t.Helper()
	ctx := context.Background()
	out := map[string]error{}
	for name, q := range map[string]string{"material": g6dMaterialQuery, "detail": g6dDetailQuery} {
		rows, err := db.QueryContext(ctx, q, g6dOIDC, "t-active")
		if err == nil {
			for rows.Next() {
			}
			err = rows.Err()
			_ = rows.Close()
		}
		out[name] = err
	}
	for name, q := range map[string]string{"lock": g6dLockQuery, "set_status": g6dSetStatusQuery} {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		args := []any{g6dOIDC, "t-active"}
		if name == "set_status" {
			args = append(args, "active", "2026-01-01T00:00:00Z")
		}
		_, out[name] = tx.ExecContext(ctx, q, args...)
		_ = tx.Rollback()
	}
	return out
}

// TestFixture_AuthG6dNegativeGrants pins least privilege on the
// provider_probe role. The role holds exactly the 18 census column
// privileges (every one live, none extra) and no table-level privilege;
// every census SELECT column is readable, sealed_secret included, and the
// four library statements run verbatim. Every statement outside the census
// is refused with 42501: any read of the hash, handle, and dedup columns;
// any INSERT; any UPDATE on the revisions or outside (status, updated_at);
// DELETE or TRUNCATE anywhere; anything on governance_audit_events,
// browser_sessions, tenants, the identity, credential, MFA, token, and
// bootstrap tables. The role is a member of no role. Sibling roles prove
// the load-bearing grants: without SELECT (sealed_secret) the material
// read is refused, and without UPDATE (status) the status flip is refused;
// a sibling without the four revision columns no G6d statement reads
// (status, created_at, activated_at, superseded_at) still runs all four,
// the slack the census records.
func TestFixture_AuthG6dNegativeGrants(t *testing.T) {
	f := newG6dFixture(t, testDEK(t), newG6dIdP(t, ""))
	ctx := context.Background()
	var roleOID uint32
	if err := f.owner.QueryRowContext(ctx, "SELECT oid FROM pg_roles WHERE rolname = $1", f.ppRole).Scan(&roleOID); err != nil {
		t.Fatalf("role oid: %v", err)
	}
	grants := authG6dGrantLine.FindAllStringSubmatch(authG6dProviderProbeGrants, -1)
	if len(grants) != authG6dCensusGrantLines {
		t.Fatalf("census grant lines = %d, want %d", len(grants), authG6dCensusGrantLines)
	}
	census := 0
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			census++
			var ok bool
			if err := f.owner.QueryRowContext(ctx, "SELECT has_column_privilege($1, $2, $3, $4)", f.ppRole, g[3], col, g[1]).Scan(&ok); err != nil || !ok {
				t.Errorf("census %s (%s) ON %s = %v %v, want held", g[1], col, g[3], ok, err)
			}
		}
	}
	if census != authG6dCensusColumns {
		t.Fatalf("census columns = %d, want %d", census, authG6dCensusColumns)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM pg_attribute a, aclexplode(a.attacl) x WHERE x.grantee = $1`, roleOID); n != authG6dCensusColumns {
		t.Errorf("column privileges held = %d, want exactly the %d census columns", n, authG6dCensusColumns)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM pg_class c, aclexplode(c.relacl) x WHERE x.grantee = $1`, roleOID); n != 0 {
		t.Errorf("table-level privileges = %d, want none", n)
	}
	db := g6bRoleDB(t, f.ppDSN)
	for _, g := range grants {
		if g[1] != "SELECT" {
			continue
		}
		cols := strings.Join(strings.Fields(g[2]), " ")
		if _, err := db.ExecContext(ctx, fmt.Sprintf("SELECT %s FROM %s LIMIT 1", cols, g[3])); err != nil {
			t.Errorf("census read of %s (%s) = %v, want allowed", g[3], cols, err)
		}
	}
	for name, err := range g6dStatementResults(t, db) {
		if err != nil {
			t.Errorf("the census role ran the library %s statement = %v, want allowed", name, err)
		}
	}
	for _, stmt := range []string{
		"SELECT provider_key_hash FROM identity_provider_configs",
		"SELECT issuer_hash FROM identity_provider_configs",
		"SELECT client_id_hash FROM identity_provider_configs",
		"SELECT credential_handle FROM identity_provider_configs",
		"SELECT duplicate_of_provider_config_id FROM identity_provider_configs",
		"SELECT * FROM identity_provider_configs",
		"SELECT configuration_hash FROM identity_provider_config_revisions",
		"SELECT metadata_hash FROM identity_provider_config_revisions",
		"SELECT metadata_handle FROM identity_provider_config_revisions",
		"SELECT credential_handle FROM identity_provider_config_revisions",
		"SELECT * FROM identity_provider_config_revisions",
		"INSERT INTO identity_provider_configs (provider_config_id) VALUES ('x')",
		"INSERT INTO identity_provider_config_revisions (provider_config_id) VALUES ('x')",
		"UPDATE identity_provider_configs SET active_revision_id = 'x'",
		"UPDATE identity_provider_configs SET tenant_id = 'x'",
		"UPDATE identity_provider_configs SET provider_key_hash = 'x'",
		"UPDATE identity_provider_configs SET tombstoned_at = now()",
		"UPDATE identity_provider_config_revisions SET status = 'active'",
		"UPDATE identity_provider_config_revisions SET sealed_secret = 'x'",
		"DELETE FROM identity_provider_configs",
		"DELETE FROM identity_provider_config_revisions",
		"TRUNCATE identity_provider_configs",
		"SELECT event_id FROM governance_audit_events",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"SELECT session_hash FROM browser_sessions",
		"UPDATE browser_sessions SET revoked_at = now()",
		"SELECT tenant_id FROM tenants",
		"SELECT password_hash FROM identity_local_credentials",
		"SELECT secret_credential_handle FROM identity_mfa_factors",
		"SELECT token_hash FROM identity_token_metadata",
		"SELECT sealed_credential FROM identity_bootstrap_credentials",
		"SELECT user_id FROM identity_users",
		"INSERT INTO identity_provider_group_role_mappings (provider_config_id) VALUES ('x')",
		"INSERT INTO identity_sign_in_policies (tenant_id) VALUES ('x')",
	} {
		g6bDenied(t, db, stmt)
	}
	var memberships int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member
WHERE r.rolname = $1`, f.ppRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("provider_probe role is a member of %d roles, want none", memberships)
	}

	for _, sib := range []struct {
		name, revoke, statement string
	}{
		{"no_sealed_secret", "REVOKE SELECT (sealed_secret) ON identity_provider_config_revisions FROM %s", "material"},
		{"no_update_status", "REVOKE UPDATE (status) ON identity_provider_configs FROM %s", "set_status"},
	} {
		results := g6dStatementResults(t, g6bRoleDB(t, g6dSibling(t, f, sib.name, sib.revoke)))
		if !g6dIsDenied(results[sib.statement]) {
			t.Errorf("%s: the library %s statement = %v, want permission denied (42501)", sib.name, sib.statement, results[sib.statement])
		}
	}
	slack := g6dSibling(t, f, "slack", "REVOKE SELECT (status, created_at, activated_at, superseded_at) ON identity_provider_config_revisions FROM %s")
	for name, err := range g6dStatementResults(t, g6bRoleDB(t, slack)) {
		if err != nil {
			t.Errorf("slack sibling: the library %s statement = %v; the four revision columns are not slack", name, err)
		}
	}
}

// g6dSibling creates a sibling login role holding the census, then runs
// revoke (a format string over the role name), and returns its DSN.
func g6dSibling(t *testing.T, f *g6dFixture, name, revoke string) string {
	t.Helper()
	role := f.ppRole + "_" + name
	if len(role) > 63 {
		role = role[:63]
	}
	dsn := g6dRole(t, f.g2Fixture, role, authG6dProviderProbeGrants)
	mustExec(t, f.owner, fmt.Sprintf(revoke, role))
	return dsn
}

// g6dIsDenied reports whether err is permission denied (42501).
func g6dIsDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501"
}
