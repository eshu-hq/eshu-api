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

// authG5bGrantLine parses one census column GRANT of
// authG5bIdentityWriteGrants.
var authG5bGrantLine = regexp.MustCompile(`GRANT (INSERT|UPDATE|SELECT) \(([^)]*)\)\s+ON\s+(\w+)\s+TO`)

// g5bRoleDB opens a connection pool logged in as the fixture's
// identity_write role.
func g5bRoleDB(t *testing.T, f *g5bFixture) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", f.iwDSN)
	if err != nil {
		t.Fatalf("open identity_write role: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// g5bDenied requires stmt to fail with permission denied (42501).
func g5bDenied(t *testing.T, db *sql.DB, stmt string) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), stmt)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("%q = %v, want permission denied (42501)", stmt, err)
	}
}

// TestFixture_AuthG5bNegativeGrants pins least privilege on the
// identity_write role. The role holds exactly the 357 census column
// privileges (every one live, none extra) and exactly ONE table-level
// privilege, DELETE on identity_local_auth_attempts; every census SELECT
// column is readable and that DELETE runs. Every statement outside the
// census is refused with 42501: SELECT on password_hash,
// password_parameters_hash, secret_credential_handle, public_key_hash, or
// recovery_code_hash; anything on identity_token_metadata, the
// provider-config tables, or governance_audit_events; any UPDATE or
// DELETE on identity_role_grants, a SELECT beyond its ON CONFLICT arbiter
// columns (the bootstrap catalog seed only inserts there), any write on
// identity_sign_in_policies; DELETE or TRUNCATE anywhere else. The role is
// a member of no role.
func TestFixture_AuthG5bNegativeGrants(t *testing.T) {
	f := newG5bFixture(t, testDEK(t))
	ctx := context.Background()
	var roleOID uint32
	if err := f.owner.QueryRowContext(ctx, "SELECT oid FROM pg_roles WHERE rolname = $1", f.iwRole).Scan(&roleOID); err != nil {
		t.Fatalf("role oid: %v", err)
	}
	grants := authG5bGrantLine.FindAllStringSubmatch(authG5bIdentityWriteGrants, -1)
	if len(grants) != authG5bCensusGrantLines {
		t.Fatalf("census grant lines = %d, want %d", len(grants), authG5bCensusGrantLines)
	}
	census := 0
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			census++
			var ok bool
			if err := f.owner.QueryRowContext(ctx, "SELECT has_column_privilege($1, $2, $3, $4)", f.iwRole, g[3], col, g[1]).Scan(&ok); err != nil || !ok {
				t.Errorf("census %s (%s) ON %s = %v %v, want held", g[1], col, g[3], ok, err)
			}
		}
	}
	if census != authG5bCensusColumns {
		t.Fatalf("census columns = %d, want %d", census, authG5bCensusColumns)
	}
	var columnACL int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_attribute a, aclexplode(a.attacl) x
WHERE x.grantee = $1`, roleOID).Scan(&columnACL); err != nil {
		t.Fatalf("column ACL: %v", err)
	}
	if columnACL != authG5bCensusColumns {
		t.Errorf("column privileges held = %d, want exactly the %d census columns", columnACL, authG5bCensusColumns)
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
		t.Errorf("table-level privileges = %v, want only identity_local_auth_attempts:DELETE", tableACL)
	}
	db := g5bRoleDB(t, f)
	for _, g := range grants {
		if g[1] != "SELECT" {
			continue
		}
		cols := strings.Join(strings.Fields(g[2]), " ")
		if _, err := db.ExecContext(ctx, fmt.Sprintf("SELECT %s FROM %s LIMIT 1", cols, g[3])); err != nil {
			t.Errorf("census read of %s (%s) = %v, want allowed", g[3], cols, err)
		}
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM identity_local_auth_attempts WHERE user_id = $1", g5bTarget); err != nil {
		t.Errorf("the one table-level DELETE (identity_local_auth_attempts) = %v, want allowed", err)
	}
	for _, stmt := range []string{
		"SELECT password_hash FROM identity_local_credentials",
		"SELECT password_parameters_hash FROM identity_local_credentials",
		"SELECT * FROM identity_local_credentials",
		"SELECT secret_credential_handle FROM identity_mfa_factors",
		"SELECT public_key_hash FROM identity_mfa_factors",
		"SELECT recovery_code_hash FROM identity_mfa_recovery_codes",
		"SELECT token_id FROM identity_token_metadata",
		"SELECT token_hash FROM identity_token_metadata",
		"INSERT INTO identity_token_metadata (token_id) VALUES ('x')",
		"UPDATE identity_token_metadata SET status = 'revoked'",
		"SELECT provider_config_id FROM identity_provider_configs",
		"SELECT credential_handle FROM identity_provider_configs",
		"SELECT sealed_secret FROM identity_provider_config_revisions",
		"INSERT INTO identity_provider_configs (provider_config_id) VALUES ('x')",
		"SELECT event_id FROM governance_audit_events",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"SELECT feature FROM identity_role_grants",
		"UPDATE identity_role_grants SET status = 'revoked'",
		"DELETE FROM identity_role_grants",
		"INSERT INTO identity_sign_in_policies (tenant_id) VALUES ('x')",
		"UPDATE identity_sign_in_policies SET require_sso = true",
		"DELETE FROM identity_users",
		"DELETE FROM identity_local_credentials",
		"DELETE FROM identity_invitations",
		"DELETE FROM identity_bootstrap_credentials",
		"DELETE FROM browser_sessions",
		"TRUNCATE identity_local_auth_attempts",
		"UPDATE identity_local_credentials SET password_hash = 'x'",
		"UPDATE identity_users SET tombstoned_at = now()",
		"UPDATE identity_bootstrap_credentials SET generated_at = now()",
		"UPDATE identity_bootstrap_credentials SET key_id = 'x'",
		"SELECT created_at FROM identity_users",
		"SELECT failed_attempts FROM identity_local_auth_attempts",
	} {
		g5bDenied(t, db, stmt)
	}
	var memberships int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member
WHERE r.rolname = $1`, f.iwRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("identity_write role is a member of %d roles, want none", memberships)
	}
}

// TestFixture_AuthG5bIdentityWriteCannotReadPasswordHash pins the G5
// privilege split (ruling section 2): the identity_write role writes
// password hashes and MFA secrets but can never read one back. After the
// dest's own admin password reset and MFA reset (through the library on
// identity_write) the rows exist with a bcrypt hash and recovery-code
// hashes (the owner sees them), the role can read the census columns of
// those rows, and every read of a hash or secret column is refused.
func TestFixture_AuthG5bIdentityWriteCannotReadPasswordHash(t *testing.T) {
	f := newG5bFixture(t, testDEK(t))
	dest, _, _ := g5bDest(t, g5bFixtureEnv(t, f))
	admin := csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)
	for _, c := range []g4Case{
		g5bCase("/api/v0/auth/local/users/"+g5bTarget+"/password", `{"password":"g5b-hash-probe-pw-1"}`, g4Case{apply: admin}),
		g5bCase("/api/v0/auth/local/users/"+g5bTarget+"/mfa-reset", `{"recovery_codes":["g5b-hash-probe-rc"]}`, g4Case{apply: admin}),
	} {
		if rec := g4Raw(dest, c); rec.Code != 204 {
			t.Fatalf("POST %s = %d, want 204", c.path, rec.Code)
		}
	}
	ctx := context.Background()
	var hash string
	if err := f.owner.QueryRowContext(ctx, `SELECT password_hash FROM identity_local_credentials
WHERE user_id = $1 AND status = 'active'`, g5bTarget).Scan(&hash); err != nil || !strings.HasPrefix(hash, "$2a$10$") {
		t.Fatalf("owner read of the reset credential: err %v, bcrypt cost-10 prefix %v", err, strings.HasPrefix(hash, "$2a$10$"))
	}
	var codes int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM identity_mfa_recovery_codes
WHERE user_id = $1 AND status = 'active' AND recovery_code_hash = $2`, g5bTarget, g5bHash("g5b-hash-probe-rc")).Scan(&codes); err != nil || codes != 1 {
		t.Fatalf("owner read of the reset recovery code = %d (err %v), want 1", codes, err)
	}
	db := g5bRoleDB(t, f)
	var status string
	if err := db.QueryRowContext(ctx, `SELECT status FROM identity_local_credentials WHERE user_id = $1 AND revoked_at IS NULL`, g5bTarget).Scan(&status); err != nil || status != "active" {
		t.Fatalf("role read of the census credential columns = %q %v, want active", status, err)
	}
	for _, stmt := range []string{
		"SELECT password_hash FROM identity_local_credentials WHERE user_id = '" + g5bTarget + "'",
		"SELECT count(*) FROM identity_local_credentials WHERE password_hash LIKE '$2a$%'",
		"SELECT secret_credential_handle FROM identity_mfa_factors WHERE user_id = '" + g5bTarget + "'",
		"SELECT recovery_code_hash FROM identity_mfa_recovery_codes WHERE user_id = '" + g5bTarget + "'",
		"SELECT count(*) FROM identity_mfa_recovery_codes WHERE recovery_code_hash IS NOT NULL",
	} {
		g5bDenied(t, db, stmt)
	}
}
