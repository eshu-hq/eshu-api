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

// authG4GrantLine parses one census GRANT of authG4SessionWriteGrants.
var authG4GrantLine = regexp.MustCompile(`GRANT (INSERT|UPDATE|SELECT) \(([^)]*)\)\s+ON (\w+) TO`)

// TestFixture_AuthG4NegativeGrants pins least privilege on the
// session_write role. The role holds exactly the 209 census column
// privileges (every one live, none extra, no table-level grant), every
// census SELECT column is readable, and every statement outside the census
// is refused with 42501: any DELETE or TRUNCATE, SELECT on
// identity_token_metadata.token_hash, any write on
// identity_sign_in_policies, any read or write of governance_audit_events,
// any password, MFA, provider-config or bootstrap secret column, and the
// columns the census leaves out. The role is a member of no role.
func TestFixture_AuthG4NegativeGrants(t *testing.T) {
	f := newG4Fixture(t)
	ctx := context.Background()
	var roleOID uint32
	if err := f.owner.QueryRowContext(ctx, "SELECT oid FROM pg_roles WHERE rolname = $1", f.swRole).Scan(&roleOID); err != nil {
		t.Fatalf("role oid: %v", err)
	}
	grants := authG4GrantLine.FindAllStringSubmatch(authG4SessionWriteGrants, -1)
	if len(grants) != 21 {
		t.Fatalf("census grant lines = %d, want 21", len(grants))
	}
	census := 0
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			census++
			var ok bool
			if err := f.owner.QueryRowContext(ctx, "SELECT has_column_privilege($1, $2, $3, $4)", f.swRole, g[3], col, g[1]).Scan(&ok); err != nil || !ok {
				t.Errorf("census %s (%s) ON %s = %v %v, want held", g[1], col, g[3], ok, err)
			}
		}
	}
	if census != authG4CensusColumns {
		t.Fatalf("census columns = %d, want %d", census, authG4CensusColumns)
	}
	var columnACL, tableACL int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_attribute a, aclexplode(a.attacl) x
WHERE x.grantee = $1`, roleOID).Scan(&columnACL); err != nil {
		t.Fatalf("column ACL: %v", err)
	}
	if columnACL != authG4CensusColumns {
		t.Errorf("column privileges held = %d, want exactly the %d census columns", columnACL, authG4CensusColumns)
	}
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_class c, aclexplode(c.relacl) x
WHERE x.grantee = $1`, roleOID).Scan(&tableACL); err != nil {
		t.Fatalf("table ACL: %v", err)
	}
	if tableACL != 0 {
		t.Errorf("table-level privileges held = %d, want none", tableACL)
	}
	db, err := sql.Open("pgx", f.swDSN)
	if err != nil {
		t.Fatalf("open session_write role: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, g := range grants {
		if g[1] != "SELECT" {
			continue
		}
		cols := strings.Join(strings.Fields(g[2]), " ")
		if _, err := db.ExecContext(ctx, fmt.Sprintf("SELECT %s FROM %s LIMIT 1", cols, g[3])); err != nil {
			t.Errorf("census read of %s (%s) = %v, want allowed", g[3], cols, err)
		}
	}
	for _, stmt := range []string{
		"DELETE FROM browser_sessions",
		"DELETE FROM identity_token_metadata",
		"TRUNCATE browser_sessions",
		"SELECT token_hash FROM identity_token_metadata",
		"SELECT * FROM identity_token_metadata",
		"SELECT last_used_at FROM identity_token_metadata",
		"SELECT created_at FROM browser_sessions",
		"UPDATE identity_token_metadata SET token_hash = 'x'",
		"UPDATE identity_token_metadata SET user_id = 'x'",
		"UPDATE browser_sessions SET session_hash = 'x'",
		"UPDATE identity_sign_in_policies SET require_sso = true",
		"INSERT INTO identity_sign_in_policies (tenant_id) VALUES ('x')",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"SELECT event_id FROM governance_audit_events",
		"UPDATE identity_users SET status = 'disabled'",
		"SELECT * FROM identity_local_credentials",
		"SELECT password_hash FROM identity_local_credentials",
		"INSERT INTO identity_local_credentials (user_id) VALUES ('x')",
		"UPDATE identity_users SET subject_id_hash = 'x'",
		"DELETE FROM identity_users",
		"DELETE FROM identity_membership_roles",
		"DELETE FROM identity_tenant_memberships",
		"UPDATE identity_membership_roles SET role_id = 'x'",
		"UPDATE identity_tenant_memberships SET status = 'disabled'",
		"INSERT INTO identity_roles (tenant_id) VALUES ('x')",
		"SELECT role_key_hash FROM identity_roles",
		"SELECT secret_credential_handle FROM identity_mfa_factors",
		"SELECT sealed_secret FROM identity_provider_config_revisions",
		"SELECT credential_handle FROM identity_provider_configs",
		"SELECT * FROM identity_bootstrap_credentials",
		"SELECT invite_code_hash FROM identity_invitations",
		"INSERT INTO workspaces (tenant_id) VALUES ('x')",
		"SELECT created_at FROM identity_membership_roles",
		"SELECT membership_source FROM identity_tenant_memberships",
		"SELECT scope_id FROM tenant_scope_grants",
		"SELECT grant_source FROM tenant_scope_grants",
		"SELECT policy_revision_hash FROM tenant_scope_grants",
		"INSERT INTO tenant_scope_grants (tenant_id) VALUES ('x')",
		"UPDATE tenant_scope_grants SET expires_at = now()",
		"DELETE FROM tenant_scope_grants",
		"SELECT * FROM ingestion_scopes",
	} {
		_, err := db.ExecContext(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%q = %v, want permission denied (42501)", stmt, err)
		}
	}
	var memberships int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member
WHERE r.rolname = $1`, f.swRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("session_write role is a member of %d roles, want none", memberships)
	}
}
