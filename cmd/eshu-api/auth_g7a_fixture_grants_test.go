// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// g7aConsumeRequest is the pinned ACS consume statement
// (core storage/postgres/saml_sso.go:302-317), verbatim, so the RETURNING
// and WHERE privilege rule is proved on the library's own SQL text.
const g7aConsumeRequest = `
WITH consumed AS (
    UPDATE identity_saml_authn_requests
    SET status = 'consumed',
        consumed_at = $4,
        updated_at = $4
    WHERE provider_config_id = $1
      AND request_id_hash = $2
      AND relay_state_hash = $3
      AND status = 'pending'
      AND consumed_at IS NULL
      AND expires_at > $4
    RETURNING return_to_path
)
SELECT COALESCE(return_to_path, '') FROM consumed
`

// g7aReserveReplay is the pinned replay reservation
// (core storage/postgres/saml_sso.go:319-334), verbatim.
const g7aReserveReplay = `
INSERT INTO identity_saml_replay_keys (
    provider_config_id,
    replay_hash,
    status,
    observed_at,
    expires_at
) VALUES (
    $1,
    $2,
    'observed',
    $3,
    $4
)
ON CONFLICT (provider_config_id, replay_hash) DO NOTHING
`

// TestFixture_AuthG7aNegativeGrants pins least privilege on the saml_login
// role. The role holds exactly the census column privileges (every one
// live, none extra) and no table-level privilege; every census SELECT
// column is readable. Every statement outside the census is refused with
// 42501: any read of password_hash, secret_credential_handle,
// sealed_credential, or token_hash; anything on governance_audit_events;
// DELETE or TRUNCATE anywhere (the SAML ledgers included); any write on
// identity_users, identity_roles, memberships, membership roles, external
// subjects, provider configs or revisions, tenants, workspaces, or sign-in
// policies; and any write to the SAML ledgers outside the census columns.
// The role is a member of no role. Sibling roles holding the census minus
// one load-bearing SELECT prove the grant is not slack: without
// SELECT(return_to_path) the library's consume statement is refused (its
// RETURNING), and without SELECT(replay_hash) the replay reservation is
// refused (its ON CONFLICT arbiter).
func TestFixture_AuthG7aNegativeGrants(t *testing.T) {
	f := newG7aFixture(t)
	ctx := context.Background()
	var roleOID uint32
	if err := f.owner.QueryRowContext(ctx, "SELECT oid FROM pg_roles WHERE rolname = $1", f.slRole).Scan(&roleOID); err != nil {
		t.Fatalf("role oid: %v", err)
	}
	grants := authG6bGrantLine.FindAllStringSubmatch(authG7aSAMLLoginGrants, -1)
	if len(grants) != authG7aCensusGrantLines {
		t.Fatalf("census grant lines = %d, want %d", len(grants), authG7aCensusGrantLines)
	}
	census := 0
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			census++
			var ok bool
			if err := f.owner.QueryRowContext(ctx, "SELECT has_column_privilege($1, $2, $3, $4)", f.slRole, g[3], col, g[1]).Scan(&ok); err != nil || !ok {
				t.Errorf("census %s (%s) ON %s = %v %v, want held", g[1], col, g[3], ok, err)
			}
		}
	}
	if census != authG7aCensusColumns {
		t.Fatalf("census columns = %d, want %d", census, authG7aCensusColumns)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM pg_attribute a, aclexplode(a.attacl) x WHERE x.grantee = $1`, roleOID); n != authG7aCensusColumns {
		t.Errorf("column privileges held = %d, want exactly the %d census columns", n, authG7aCensusColumns)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM pg_class c, aclexplode(c.relacl) x WHERE x.grantee = $1`, roleOID); n != 0 {
		t.Errorf("table-level privileges = %d, want none", n)
	}
	db := g6bRoleDB(t, f.slDSN)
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
		"SELECT password_hash FROM identity_local_credentials",
		"SELECT secret_credential_handle FROM identity_mfa_factors",
		"SELECT sealed_credential FROM identity_bootstrap_credentials",
		"SELECT token_hash FROM identity_token_metadata",
		"SELECT event_id FROM governance_audit_events",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"SELECT * FROM identity_saml_authn_requests",
		"SELECT issued_at FROM identity_saml_authn_requests",
		"SELECT * FROM identity_saml_replay_keys",
		"SELECT * FROM identity_provider_configs",
		"SELECT credential_handle FROM identity_provider_configs",
		"SELECT * FROM identity_provider_config_revisions",
		"SELECT email_hash FROM identity_external_subjects",
		"SELECT created_at FROM browser_sessions",
		"DELETE FROM identity_saml_authn_requests",
		"DELETE FROM identity_saml_replay_keys",
		"DELETE FROM browser_sessions",
		"DELETE FROM identity_users",
		"TRUNCATE identity_saml_replay_keys",
		"UPDATE identity_saml_authn_requests SET request_id_hash = 'x'",
		"UPDATE identity_saml_authn_requests SET return_to_path = 'x'",
		"UPDATE identity_saml_replay_keys SET status = 'x'",
		"UPDATE identity_users SET status = 'disabled'",
		"INSERT INTO identity_users (user_id) VALUES ('x')",
		"UPDATE identity_roles SET status = 'x'",
		"INSERT INTO identity_roles (tenant_id) VALUES ('x')",
		"UPDATE identity_tenant_memberships SET status = 'x'",
		"INSERT INTO identity_membership_roles (tenant_id) VALUES ('x')",
		"UPDATE identity_external_subjects SET status = 'x'",
		"INSERT INTO identity_external_subjects (external_identity_id) VALUES ('x')",
		"UPDATE identity_provider_configs SET status = 'x'",
		"INSERT INTO identity_provider_configs (provider_config_id) VALUES ('x')",
		"UPDATE identity_provider_config_revisions SET sealed_secret = 'x'",
		"UPDATE tenants SET status = 'x'",
		"UPDATE workspaces SET status = 'x'",
		"INSERT INTO identity_sign_in_policies (tenant_id) VALUES ('x')",
		"UPDATE identity_sign_in_policies SET sso_admin_verified_at = now()",
		"INSERT INTO identity_token_metadata (token_id) VALUES ('x')",
	} {
		g6bDenied(t, db, stmt)
	}
	var memberships int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member
WHERE r.rolname = $1`, f.slRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("saml_login role is a member of %d roles, want none", memberships)
	}

	consume := []any{g7aProvider, "rh-none", "relay-none", "2026-01-01T00:00:00Z"}
	reserve := []any{g7aProvider, "replay-g7a-probe", "2026-01-01T00:00:00Z", "2026-01-01T01:00:00Z"}
	for _, leg := range []struct {
		stmt string
		args []any
	}{{g7aConsumeRequest, consume}, {g7aReserveReplay, reserve}} {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		if _, err := tx.ExecContext(ctx, leg.stmt, leg.args...); err != nil {
			t.Errorf("the census role ran the library statement %.40q = %v, want allowed", leg.stmt, err)
		}
		_ = tx.Rollback()
	}
	for _, drop := range []struct {
		table, col, stmt string
		args             []any
	}{
		{"identity_saml_authn_requests", "return_to_path", g7aConsumeRequest, consume},
		{"identity_saml_replay_keys", "replay_hash", g7aReserveReplay, reserve},
	} {
		short := g7aShortRole(t, f, drop.table, drop.col)
		g6bDenied(t, g6bRoleDB(t, short), drop.stmt, drop.args...)
	}
}

// g7aShortRole creates a sibling login role holding the census minus
// SELECT (col) on table and returns its DSN.
func g7aShortRole(t *testing.T, f *g7aFixture, table, col string) string {
	t.Helper()
	role := f.slRole + "_no_" + col
	if len(role) > 63 {
		role = role[:63]
	}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", role, g2FixturePassword))
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+role)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+role)
	})
	mustExec(t, f.owner, fmt.Sprintf(authG7aSAMLLoginGrants, role))
	mustExec(t, f.owner, fmt.Sprintf("REVOKE SELECT (%s) ON %s FROM %s", col, table, role))
	return dsnWith(t, f.base, f.scratch, role, g2FixturePassword)
}
