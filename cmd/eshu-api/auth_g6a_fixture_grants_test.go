// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// authG6aGrantLine parses one census column GRANT of
// authG6aAdminWriteGrants.
var authG6aGrantLine = regexp.MustCompile(`GRANT (INSERT|UPDATE|SELECT) \(([^)]*)\)\s+ON\s+(\w+)\s+TO`)

// g6aRoleDB opens a connection pool logged in as dsn's role.
func g6aRoleDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open fixture role: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestFixture_AuthG6aNegativeGrants pins least privilege on the admin_write
// role. The role holds exactly the 117 census column privileges (every one
// live, none extra), no table-level privilege, and is a member of no role;
// every census SELECT column is readable. Every statement outside the
// census is refused with 42501: a read of password_hash,
// secret_credential_handle, sealed_credential, token_hash, sealed_secret,
// credential_handle, session_hash or csrf_token_hash; anything on
// governance_audit_events; a write the library never issues
// (browser_sessions INSERT or scope rewrite, the sso_admin_verified
// columns, identity_users, identity_roles); and DELETE or TRUNCATE on
// every table in the schema.
func TestFixture_AuthG6aNegativeGrants(t *testing.T) {
	f := newG6aFixture(t)
	ctx := context.Background()
	var roleOID uint32
	if err := f.owner.QueryRowContext(ctx, "SELECT oid FROM pg_roles WHERE rolname = $1", f.awRole).Scan(&roleOID); err != nil {
		t.Fatalf("role oid: %v", err)
	}
	grants := authG6aGrantLine.FindAllStringSubmatch(authG6aAdminWriteGrants, -1)
	if len(grants) != authG6aCensusGrantLines {
		t.Fatalf("census grant lines = %d, want %d", len(grants), authG6aCensusGrantLines)
	}
	census := 0
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			census++
			var ok bool
			if err := f.owner.QueryRowContext(ctx, "SELECT has_column_privilege($1, $2, $3, $4)", f.awRole, g[3], col, g[1]).Scan(&ok); err != nil || !ok {
				t.Errorf("census %s (%s) ON %s = %v %v, want held", g[1], col, g[3], ok, err)
			}
		}
	}
	if census != authG6aCensusColumns {
		t.Fatalf("census columns = %d, want %d", census, authG6aCensusColumns)
	}
	var columnACL, tableACL, memberships int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_attribute a, aclexplode(a.attacl) x WHERE x.grantee = $1`, roleOID).Scan(&columnACL); err != nil {
		t.Fatalf("column ACL: %v", err)
	}
	if columnACL != authG6aCensusColumns {
		t.Errorf("column privileges held = %d, want exactly the %d census columns", columnACL, authG6aCensusColumns)
	}
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_class c, aclexplode(c.relacl) x WHERE x.grantee = $1`, roleOID).Scan(&tableACL); err != nil {
		t.Fatalf("table ACL: %v", err)
	}
	if tableACL != 0 {
		t.Errorf("table-level privileges = %d, want none", tableACL)
	}
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member
WHERE r.rolname = $1`, f.awRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("admin_write role is a member of %d roles, want none", memberships)
	}
	db := g6aRoleDB(t, f.awDSN)
	for _, g := range grants {
		if g[1] != "SELECT" {
			continue
		}
		cols := strings.Join(strings.Fields(g[2]), " ")
		if _, err := db.ExecContext(ctx, fmt.Sprintf("SELECT %s FROM %s LIMIT 1", cols, g[3])); err != nil {
			t.Errorf("census read of %s (%s) = %v, want allowed", g[3], cols, err)
		}
	}
	denied := []string{
		"SELECT password_hash FROM identity_local_credentials",
		"SELECT user_id FROM identity_local_credentials",
		"SELECT secret_credential_handle FROM identity_mfa_factors",
		"SELECT recovery_code_hash FROM identity_mfa_recovery_codes",
		"SELECT sealed_credential FROM identity_bootstrap_credentials",
		"SELECT token_hash FROM identity_token_metadata",
		"SELECT token_id FROM identity_token_metadata",
		"SELECT sealed_secret FROM identity_provider_config_revisions",
		"SELECT configuration FROM identity_provider_config_revisions",
		"SELECT credential_handle FROM identity_provider_configs",
		"SELECT * FROM identity_provider_configs",
		"SELECT session_hash FROM browser_sessions",
		"SELECT csrf_token_hash FROM browser_sessions",
		"SELECT invite_code_hash FROM identity_invitations",
		"SELECT subject_id_hash FROM identity_users",
		"SELECT event_id FROM governance_audit_events",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"INSERT INTO browser_sessions (session_hash) VALUES ('x')",
		"UPDATE browser_sessions SET all_scopes = true",
		"UPDATE browser_sessions SET tenant_id = 't-xtn'",
		"UPDATE identity_sign_in_policies SET sso_admin_verified_at = now()",
		"INSERT INTO identity_sign_in_policies (tenant_id, sso_admin_verified_at) VALUES ('x', now())",
		"UPDATE identity_users SET status = 'disabled'",
		"UPDATE identity_roles SET status = 'revoked'",
		"UPDATE identity_invitations SET role_id = 'r-x'",
		"UPDATE identity_provider_configs SET status = 'active'",
		"INSERT INTO identity_invitations (invite_id) VALUES ('x')",
	}
	rows, err := f.owner.QueryContext(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY 1`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	tables := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		denied = append(denied, "DELETE FROM "+name, "TRUNCATE "+name)
		tables++
	}
	_ = rows.Close()
	if tables < 20 {
		t.Fatalf("listed %d tables, want the full pinned schema", tables)
	}
	for _, stmt := range denied {
		g6aDenied(t, db, stmt)
	}
}

// isPermissionDenied reports whether err is PostgreSQL permission denied
// (42501).
func isPermissionDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501"
}

// g6aDenied requires stmt to fail with permission denied (42501) on db.
func g6aDenied(t *testing.T, db *sql.DB, stmt string) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), stmt)
	if !isPermissionDenied(err) {
		t.Errorf("%q = %v, want permission denied (42501)", stmt, err)
	}
}

// TestFixture_AuthG6aXmaxColumnGrant pins the proven census finding that
// RETURNING (xmax = 0) needs GRANT SELECT (xmax) under column-only grants.
// A second role holding the census minus the two xmax grants runs the
// library's own role-assignment grant and IdP mapping create SQL and is
// refused with 42501, while the census role runs both (rolled back); and a
// dest booted on the stripped role answers the role-assignment grant with
// the library's 500 where the census dest answers 200.
func TestFixture_AuthG6aXmaxColumnGrant(t *testing.T) {
	f := newG6aFixture(t)
	core, _ := failingCore(t)
	stripped := strings.ReplaceAll(authG6aAdminWriteGrants, ", xmax)", ")")
	if strings.Contains(stripped, "xmax") || strings.Count(authG6aAdminWriteGrants, "xmax") != 2 {
		t.Fatal("the census must carry exactly the two xmax grants")
	}
	noXmaxRole := "g6anox_" + strings.TrimPrefix(f.sessRole, "g2sess_")
	noXmaxDSN := g6aCreateRole(t, f.g2Fixture, noXmaxRole, stripped)
	now := time.Now().UTC()
	// The library's SQL verbatim in shape (core:
	// storage/postgres/identity_admin_mutations_sql.go:100-124, :149-177).
	grantSQL := `INSERT INTO identity_membership_roles (tenant_id, workspace_id, user_id, role_id, assignment_source, status,
policy_revision_hash, effective_at, expires_at, tombstoned_at, created_at, updated_at)
VALUES ('t-active', 'w-1', $1, 'r-reader', 'admin', 'active', 'sha256:x', $2, NULL, NULL, $2, $2)
ON CONFLICT (tenant_id, workspace_id, user_id, role_id) DO UPDATE
SET status = 'active', assignment_source = EXCLUDED.assignment_source, policy_revision_hash = EXCLUDED.policy_revision_hash,
effective_at = EXCLUDED.effective_at, expires_at = NULL, tombstoned_at = NULL, updated_at = EXCLUDED.updated_at
RETURNING status, (xmax = 0) AS inserted`
	mappingSQL := `INSERT INTO identity_provider_group_role_mappings (provider_config_id, external_group_hash, tenant_id, workspace_id,
role_id, status, mapping_source, policy_revision_hash, effective_at, expires_at, tombstoned_at, created_at, updated_at)
VALUES ('pc-act', $1, 't-active', 'w-1', 'r-reader', 'active', 'admin', 'sha256:x', $2, NULL, NULL, $2, $2)
ON CONFLICT (provider_config_id, external_group_hash, tenant_id, workspace_id, role_id) DO UPDATE
SET status = 'active', mapping_source = EXCLUDED.mapping_source, policy_revision_hash = EXCLUDED.policy_revision_hash,
effective_at = EXCLUDED.effective_at, expires_at = NULL, tombstoned_at = NULL, updated_at = EXCLUDED.updated_at
RETURNING encode(sha256(convert_to(provider_config_id || ':' || tenant_id || ':' || workspace_id || ':' || role_id || ':' ||
external_group_hash, 'UTF8')), 'hex') AS mapping_ref, status, (xmax = 0) AS inserted`
	for _, leg := range []struct {
		name string
		dsn  string
		ok   bool
	}{{"census", f.awDSN, true}, {"no xmax", noXmaxDSN, false}} {
		db := g6aRoleDB(t, leg.dsn)
		for _, q := range []struct {
			name, sql string
			arg       any
		}{{"role grant", grantSQL, g6aMember}, {"mapping create", mappingSQL, g2Hash("g6a-xmax-group")}} {
			tx, err := db.BeginTx(context.Background(), nil)
			if err != nil {
				t.Fatalf("%s: begin: %v", leg.name, err)
			}
			_, err = tx.ExecContext(context.Background(), q.sql, q.arg, now)
			_ = tx.Rollback()
			if leg.ok && err != nil {
				t.Errorf("%s %s = %v, want allowed", leg.name, q.name, err)
			}
			if !leg.ok && !isPermissionDenied(err) {
				t.Errorf("%s %s = %v, want permission denied (42501)", leg.name, q.name, err)
			}
		}
	}
	grant := g6aCase(http.MethodPost, "/api/v0/auth/admin/role-assignments", g6aGrantBody(g6aMember, "r-reader"),
		g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)})
	env := g6aFixtureEnv(t, f)
	// The broken dest's AuthWrite login is the cohesive union (#889)
	// with the G6a census stripped of its xmax grants: session
	// resolution still works, so the grant reaches the library SQL
	// and fails there, not in the chain.
	brokenRole := "g6anoxb_" + strings.TrimPrefix(f.sessRole, "g2sess_")
	env["ESHU_API_AUTH_WRITE_DSN"] = g6aCreateRole(t, f.g2Fixture, brokenRole,
		authG2SessionGrants+authG3AdminReadGrants+authG4SessionWriteGrants+
			authG5aIdentityLoginGrants+authG5bIdentityWriteGrants+stripped)
	broken, _, _ := g6aDest(t, core.URL, env)
	if rec := g4Raw(broken, grant); rec.Code != http.StatusInternalServerError {
		t.Errorf("grant on the role without SELECT (xmax) = %d, want the library 500", rec.Code)
	}
	good, _, _ := g6aDest(t, core.URL, g6aFixtureEnv(t, f))
	if rec := g4Raw(good, grant); rec.Code != http.StatusOK {
		t.Errorf("grant on the census role = %d, want 200", rec.Code)
	}
}
