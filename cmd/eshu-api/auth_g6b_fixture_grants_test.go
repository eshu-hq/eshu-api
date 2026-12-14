// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// authG6bGrantLine parses one census column GRANT of
// authG6bProviderWriteGrants.
var authG6bGrantLine = regexp.MustCompile(`GRANT (INSERT|UPDATE|SELECT) \(([^)]*)\)\s+ON\s+(\w+)\s+TO`)

// g6bRoleDB opens a pool logged in as dsn's role.
func g6bRoleDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open role: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// g6bDenied requires stmt to fail with permission denied (42501).
func g6bDenied(t *testing.T, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), stmt, args...)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("%.90q = %v, want permission denied (42501)", stmt, err)
	}
}

// g6bInsertConfig is the pinned create statement
// (core storage/postgres/identity_provider_config_writes_sql.go
// insertProviderConfigQuery), verbatim (TestAuthG6bInsertConfigMatchesPinnedModule),
// so the arbiter privilege checks run the library's own SQL text.
const g6bInsertConfig = `
INSERT INTO identity_provider_configs (
    provider_config_id,
    tenant_id,
    provider_kind,
    provider_key_hash,
    status,
    issuer_hash,
    metadata_url_hash,
    entity_id_hash,
    client_id_hash,
    credential_handle,
    active_revision_id,
    duplicate_of_provider_config_id,
    created_at,
    updated_at,
    tombstoned_at,
    display_label,
    brand_preset
) VALUES ($1, $2, $3, $4, 'draft', $5, $6, $7, $8, NULL, NULL, NULL, $9, $9, NULL, $10, $11)
ON CONFLICT DO NOTHING
RETURNING provider_config_id
`

// TestAuthG6bInsertConfigMatchesPinnedModule keeps g6bInsertConfig
// byte-identical to the pinned library's insertProviderConfigQuery, so the
// arbiter checks below run the statement production runs.
func TestAuthG6bInsertConfigMatchesPinnedModule(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("go list the pinned library module: %v", err)
	}
	file := filepath.Join(strings.TrimSpace(string(out)), "internal", "storage", "postgres", "identity_provider_config_writes_sql.go")
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	if !strings.Contains(string(src), "const insertProviderConfigQuery = `"+g6bInsertConfig+"`") {
		t.Errorf("g6bInsertConfig is not byte-identical to insertProviderConfigQuery in the pinned %s", file)
	}
}

// TestFixture_AuthG6bNegativeGrants pins least privilege on the
// provider_write role. The role holds exactly the 43 census column
// privileges (every one live, none extra) and no table-level privilege;
// every census SELECT column is readable. Every statement outside the
// census is refused with 42501: any read of sealed_secret, configuration,
// configuration_hash, metadata_handle, or credential_handle; any write to
// identity_provider_configs or its revisions outside the census columns;
// DELETE or TRUNCATE anywhere; anything on governance_audit_events,
// browser_sessions, the local credential, MFA, token, and bootstrap
// tables. The role is a member of no role. No statement reads xmax.
// Since coreserve v0.9.22 (core #12774) the create is ON CONFLICT DO
// NOTHING with no inference target, so it reads no arbiter column: a
// sibling role holding the census minus SELECT (provider_key_hash) or
// minus SELECT (tombstoned_at) runs the library's create statement
// verbatim and is allowed. Those two SELECTs are slack for the create
// (kept so a provisioned role is not narrowed by the pin); before
// v0.9.22 the same sibling roles were refused the arbiter statement.
func TestFixture_AuthG6bNegativeGrants(t *testing.T) {
	f := newG6bFixture(t, testDEK(t))
	ctx := context.Background()
	var roleOID uint32
	if err := f.owner.QueryRowContext(ctx, "SELECT oid FROM pg_roles WHERE rolname = $1", f.pwRole).Scan(&roleOID); err != nil {
		t.Fatalf("role oid: %v", err)
	}
	grants := authG6bGrantLine.FindAllStringSubmatch(authG6bProviderWriteGrants, -1)
	if len(grants) != authG6bCensusGrantLines {
		t.Fatalf("census grant lines = %d, want %d", len(grants), authG6bCensusGrantLines)
	}
	census := 0
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			census++
			var ok bool
			if err := f.owner.QueryRowContext(ctx, "SELECT has_column_privilege($1, $2, $3, $4)", f.pwRole, g[3], col, g[1]).Scan(&ok); err != nil || !ok {
				t.Errorf("census %s (%s) ON %s = %v %v, want held", g[1], col, g[3], ok, err)
			}
		}
	}
	if census != authG6bCensusColumns {
		t.Fatalf("census columns = %d, want %d", census, authG6bCensusColumns)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM pg_attribute a, aclexplode(a.attacl) x WHERE x.grantee = $1`, roleOID); n != authG6bCensusColumns {
		t.Errorf("column privileges held = %d, want exactly the %d census columns", n, authG6bCensusColumns)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM pg_class c, aclexplode(c.relacl) x WHERE x.grantee = $1`, roleOID); n != 0 {
		t.Errorf("table-level privileges = %d, want none", n)
	}
	db := g6bRoleDB(t, f.pwDSN)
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
		"SELECT sealed_secret FROM identity_provider_config_revisions",
		"SELECT configuration FROM identity_provider_config_revisions",
		"SELECT configuration_hash FROM identity_provider_config_revisions",
		"SELECT metadata_handle FROM identity_provider_config_revisions",
		"SELECT * FROM identity_provider_config_revisions",
		"SELECT count(*) FROM identity_provider_config_revisions WHERE sealed_secret IS NOT NULL",
		"SELECT credential_handle FROM identity_provider_configs",
		"SELECT issuer_hash FROM identity_provider_configs",
		"SELECT * FROM identity_provider_configs",
		"UPDATE identity_provider_config_revisions SET sealed_secret = 'x'",
		"UPDATE identity_provider_config_revisions SET configuration = 'x'",
		"UPDATE identity_provider_configs SET provider_key_hash = 'x'",
		"UPDATE identity_provider_configs SET tenant_id = 'x'",
		"UPDATE identity_provider_configs SET tombstoned_at = now()",
		"DELETE FROM identity_provider_configs",
		"DELETE FROM identity_provider_config_revisions",
		"TRUNCATE identity_provider_config_revisions",
		"SELECT event_id FROM governance_audit_events",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"SELECT session_hash FROM browser_sessions",
		"UPDATE browser_sessions SET revoked_at = now()",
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
WHERE r.rolname = $1`, f.pwRole).Scan(&memberships); err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("provider_write role is a member of %d roles, want none", memberships)
	}
	if strings.Contains(authG6bProviderWriteGrants, "xmax") {
		t.Error("the census grants xmax; no provider_write statement reads it")
	}

	args := []any{"pc-g6b-arbiter", "t-active", "external_oidc", g2Hash("g6b-arbiter-key"), nil, nil, nil, nil, "2026-01-01T00:00:00Z", nil, nil}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := tx.ExecContext(ctx, g6bInsertConfig, args...); err != nil {
		t.Errorf("the census role ran the library create statement = %v, want allowed", err)
	}
	_ = tx.Rollback()
	for _, drop := range []string{"provider_key_hash", "tombstoned_at"} {
		short := g6bRoleDB(t, g6bShortRole(t, f, drop))
		tx, err := short.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin without SELECT (%s): %v", drop, err)
		}
		if _, err := tx.ExecContext(ctx, g6bInsertConfig, args...); err != nil {
			t.Errorf("the census minus SELECT (%s) ran the targetless create = %v, want allowed", drop, err)
		}
		_ = tx.Rollback()
	}
}

// g6bShortRole creates a sibling login role holding the census minus
// SELECT (col) on identity_provider_configs and returns its DSN.
func g6bShortRole(t *testing.T, f *g6bFixture, col string) string {
	t.Helper()
	role := f.pwRole + "_no_" + col
	if len(role) > 63 {
		role = role[:63]
	}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", role, g2FixturePassword))
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+role)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+role)
	})
	mustExec(t, f.owner, fmt.Sprintf(authG6bProviderWriteGrants, role))
	mustExec(t, f.owner, fmt.Sprintf("REVOKE SELECT (%s) ON identity_provider_configs FROM %s", col, role))
	return dsnWith(t, f.base, f.scratch, role, g2FixturePassword)
}

// TestFixture_AuthG6bCannotSelectSealedSecret pins the G6b privilege split
// (ruling section 2): the provider_write role seals and INSERTs a
// revision's secret and configuration but can never read either back.
// After the dest's own OIDC create (through the library on
// provider_write), the owner sees an ESK1 envelope that carries no
// plaintext, and the configuration row carries no secret; the role reads
// the census columns of that revision, and every read of sealed_secret or
// configuration is refused, including through RETURNING.
func TestFixture_AuthG6bCannotSelectSealedSecret(t *testing.T) {
	f := newG6bFixture(t, testDEK(t))
	dest, _, _ := g6bDest(t, g6bFixtureEnv(t, f))
	const secret = "g6b-sealed-probe-secret"
	rec := g4Raw(dest, g6bCase("/api/v0/auth/admin/provider-configs", g6bOIDCBody("pc-g6b-sealed", "cid-g6b-sealed", secret),
		g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid)}))
	var created struct {
		RevisionID string `json:"revision_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusOK || created.RevisionID == "" {
		t.Fatalf("create = %d (decode err %v), want 200 with a revision id", rec.Code, err)
	}
	ctx := context.Background()
	var sealed, configuration string
	if err := f.owner.QueryRowContext(ctx, `SELECT sealed_secret, configuration FROM identity_provider_config_revisions
WHERE provider_config_id = 'pc-g6b-sealed' AND revision_id = $1 AND status = 'active'`, created.RevisionID).Scan(&sealed, &configuration); err != nil {
		t.Fatalf("owner read of the sealed revision: %v", err)
	}
	if !strings.HasPrefix(sealed, "ESK1.") || strings.Contains(sealed, secret) {
		t.Fatalf("sealed_secret is not an ESK1 envelope free of the plaintext (envelope prefix %v)", strings.HasPrefix(sealed, "ESK1."))
	}
	if strings.Contains(configuration, secret) {
		t.Fatal("the configuration column carries the client secret")
	}
	db := g6bRoleDB(t, f.pwDSN)
	var status string
	if err := db.QueryRowContext(ctx, `SELECT status FROM identity_provider_config_revisions
WHERE provider_config_id = 'pc-g6b-sealed' AND revision_id = $1`, created.RevisionID).Scan(&status); err != nil || status != "active" {
		t.Fatalf("role read of the census revision columns = %q %v, want active", status, err)
	}
	for _, stmt := range []string{
		"SELECT sealed_secret FROM identity_provider_config_revisions WHERE provider_config_id = 'pc-g6b-sealed'",
		"SELECT configuration FROM identity_provider_config_revisions WHERE provider_config_id = 'pc-g6b-sealed'",
		"SELECT count(*) FROM identity_provider_config_revisions WHERE sealed_secret LIKE 'ESK1.%'",
		"SELECT count(*) FROM identity_provider_config_revisions WHERE configuration LIKE '%client%'",
		"UPDATE identity_provider_config_revisions SET status = status WHERE provider_config_id = 'pc-g6b-sealed' RETURNING sealed_secret",
		"UPDATE identity_provider_config_revisions SET status = status WHERE provider_config_id = 'pc-g6b-sealed' RETURNING configuration",
	} {
		g6bDenied(t, db, stmt)
	}
}
