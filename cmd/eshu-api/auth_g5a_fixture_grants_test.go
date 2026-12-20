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

// authG5aGrantLine parses one census column GRANT of
// authG5aIdentityLoginGrants.
var authG5aGrantLine = regexp.MustCompile(`GRANT (INSERT|UPDATE|SELECT) \(([^)]*)\)\s+ON (\w+) TO`)

// TestFixture_AuthG5aNegativeGrants pins least privilege on the
// identity_login role. The role holds exactly the 208 census column
// privileges (every one live, none extra) and exactly one table-level
// privilege, the DELETE on identity_local_auth_attempts; every census
// SELECT column is readable; and every statement outside the census is
// refused with 42501: SELECT on the bootstrap envelope key (key_id), a
// bootstrap write beyond the consume columns, any write on identity_users,
// identity_roles,
// identity_tenant_memberships, identity_membership_roles or
// identity_invitations, anything on identity_token_metadata, the
// provider-config tables or governance_audit_events, any other DELETE or
// TRUNCATE, and the columns the census leaves out. The role is a member of
// no role.
func TestFixture_AuthG5aNegativeGrants(t *testing.T) {
	f := newG5aFixture(t)
	ctx := context.Background()
	var roleOID uint32
	if err := f.owner.QueryRowContext(ctx, "SELECT oid FROM pg_roles WHERE rolname = $1", f.loginRole).Scan(&roleOID); err != nil {
		t.Fatalf("role oid: %v", err)
	}
	grants := authG5aGrantLine.FindAllStringSubmatch(authG5aIdentityLoginGrants, -1)
	if len(grants) != authG5aCensusGrantLines {
		t.Fatalf("census column grant lines = %d, want %d", len(grants), authG5aCensusGrantLines)
	}
	census := 0
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			census++
			var ok bool
			if err := f.owner.QueryRowContext(ctx, "SELECT has_column_privilege($1, $2, $3, $4)", f.loginRole, g[3], col, g[1]).Scan(&ok); err != nil || !ok {
				t.Errorf("census %s (%s) ON %s = %v %v, want held", g[1], col, g[3], ok, err)
			}
		}
	}
	if census != authG5aCensusColumns {
		t.Fatalf("census columns = %d, want %d", census, authG5aCensusColumns)
	}
	var columnACL int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_attribute a, aclexplode(a.attacl) x
WHERE x.grantee = $1`, roleOID).Scan(&columnACL); err != nil {
		t.Fatalf("column ACL: %v", err)
	}
	if columnACL != authG5aCensusColumns {
		t.Errorf("column privileges held = %d, want exactly the %d census columns", columnACL, authG5aCensusColumns)
	}
	var tableACL []string
	rows, err := f.owner.QueryContext(ctx, `SELECT c.relname || ':' || x.privilege_type FROM pg_class c, aclexplode(c.relacl) x
WHERE x.grantee = $1 ORDER BY 1`, roleOID)
	if err != nil {
		t.Fatalf("table ACL: %v", err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatalf("table ACL scan: %v", err)
		}
		tableACL = append(tableACL, s)
	}
	_ = rows.Close()
	if strings.Join(tableACL, ",") != "identity_local_auth_attempts:DELETE" {
		t.Errorf("table-level privileges = %v, want only the DELETE on identity_local_auth_attempts", tableACL)
	}

	db, err := sql.Open("pgx", f.loginDSN)
	if err != nil {
		t.Fatalf("open identity_login role: %v", err)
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
	if _, err := db.ExecContext(ctx, "DELETE FROM identity_local_auth_attempts WHERE user_id = 'g5a-no-such-user'"); err != nil {
		t.Errorf("the one table-level DELETE = %v, want allowed", err)
	}
	for _, stmt := range []string{
		// The bootstrap envelope is blanked and never read. Since
		// coreserve v0.9.24 (migration 533) the consume statement predicates
		// on envelope_present, so the login role holds no SELECT on
		// sealed_credential (see authG5aIdentityLoginGrants); the ciphertext,
		// key_id, the hashes, and the rename columns all stay out.
		"SELECT sealed_credential FROM identity_bootstrap_credentials",
		"SELECT key_id FROM identity_bootstrap_credentials",
		"SELECT username_hash FROM identity_bootstrap_credentials",
		"SELECT * FROM identity_bootstrap_credentials",
		"UPDATE identity_bootstrap_credentials SET key_id = 'x'",
		"UPDATE identity_bootstrap_credentials SET subject_id_hash = 'x'",
		"UPDATE identity_bootstrap_credentials SET username_hash = 'x'",
		"SELECT password_parameters_hash FROM identity_local_credentials",
		// No write on the identity, role, membership, or invitation tables.
		"UPDATE identity_users SET status = 'disabled'",
		"INSERT INTO identity_users (user_id) VALUES ('x')",
		"UPDATE identity_roles SET status = 'x'",
		"INSERT INTO identity_roles (tenant_id) VALUES ('x')",
		"UPDATE identity_tenant_memberships SET status = 'x'",
		"INSERT INTO identity_tenant_memberships (tenant_id) VALUES ('x')",
		"UPDATE identity_membership_roles SET status = 'x'",
		"INSERT INTO identity_membership_roles (tenant_id) VALUES ('x')",
		"UPDATE identity_invitations SET status = 'x'",
		"INSERT INTO identity_invitations (invite_id) VALUES ('x')",
		"SELECT invite_code_hash FROM identity_invitations",
		"UPDATE identity_role_grants SET status = 'x'",
		"UPDATE identity_sign_in_policies SET require_sso = true",
		"UPDATE workspaces SET status = 'x'",
		"UPDATE tenants SET status = 'x'",
		// Nothing on tokens, provider config, or the audit table.
		"SELECT token_id FROM identity_token_metadata",
		"INSERT INTO identity_token_metadata (token_id) VALUES ('x')",
		"SELECT credential_handle FROM identity_provider_configs",
		"SELECT sealed_secret FROM identity_provider_config_revisions",
		"SELECT event_id FROM governance_audit_events",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		// No other DELETE, no TRUNCATE.
		"DELETE FROM browser_sessions",
		"DELETE FROM identity_local_credentials",
		"DELETE FROM identity_mfa_factors",
		"DELETE FROM identity_mfa_recovery_codes",
		"DELETE FROM identity_break_glass_windows",
		"DELETE FROM identity_bootstrap_credentials",
		"TRUNCATE identity_local_auth_attempts",
		// Columns the census leaves out.
		"UPDATE identity_local_credentials SET password_hash = 'x'",
		"UPDATE identity_mfa_factors SET secret_credential_handle = 'x'",
		"UPDATE identity_mfa_recovery_codes SET recovery_code_hash = 'x'",
		"UPDATE identity_break_glass_windows SET status = 'active'",
		"UPDATE browser_sessions SET session_hash = 'x'",
		"SELECT created_at FROM browser_sessions",
		"SELECT reason_code FROM identity_break_glass_windows",
		"SELECT factor_id FROM identity_mfa_recovery_codes",
		"INSERT INTO identity_mfa_recovery_codes (user_id) VALUES ('x')",
	} {
		_, err := db.ExecContext(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%q = %v, want permission denied (42501)", stmt, err)
		}
	}
	var memberships int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member
WHERE r.rolname = $1`, f.loginRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("identity_login role is a member of %d roles, want none", memberships)
	}
}
