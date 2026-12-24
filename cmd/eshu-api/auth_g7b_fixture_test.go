// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Auth-G7b fixture harness (eshu-hq/eshu-api#609). The TestFixture_AuthG7b*
// suites run only when ESHU_API_AUTH_G7B_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g7b-fixtures
// job, which fails on any skip.
//
// The fixtures prove the oauth_login privilege census and the state-store
// exactly-once semantics directly, egress-free, over the library's own SQL
// text. The mounted login-guard leg (auth_g7b_fixture_mounted_test.go)
// boots the dest library mux over this same fixture and runs the
// strict-versus-permissive login start against an in-process mock OIDC
// issuer; the full egress differential against deployed mock IdPs is the
// L2 leaf (eshu-hq/eshu-api#611), named in
// docs/decisions/auth-g7b-census.md.
//
// Each fixture builds the G2 fixture (pinned core DDL, the session and
// audit roles, the G2 seed) on that cluster, then the oauth_login login
// role with the census grants and the G7b seed rows below.

// authG7bFixtureDSNEnv names the fixture cluster DSN.
const authG7bFixtureDSNEnv = "ESHU_API_AUTH_G7B_PG_DSN"

// authG7bOAuthLoginRole is the census role name (G6/G7 ruling section 2).
// The fixture suffixes it per run so reruns and a crashed run's leftover
// never collide.
const authG7bOAuthLoginRole = "eshu_api_authlib_oauth_login"

// authG7bOAuthLoginGrants is the live oauth_login role's 216-column grant
// set (62 INSERT, 37 UPDATE, 117 SELECT; eshu-hq/eshu-api#642), derived
// column for column from the pinned library SQL at coreserve v0.9.3's core
// pin (v0.0.0-20261206054943-17d640193f8d):
//
//   - the state create upserts (core storage/postgres/oidc_login_schema.go
//     createOIDCLoginStateQuery, github_login_schema.go
//     createGitHubLoginStateQuery): INSERT/UPDATE identity_provider_configs
//     on conflict, then INSERT the state row;
//   - the state consumes (consumeOIDCLoginStateQuery,
//     consumeGitHubLoginStateQuery): UPDATE consumed_at/updated_at with the
//     consume RETURNING list;
//   - the active DB-backed provider revision read
//     (identity_provider_config_login_reads.go
//     selectActiveProviderConfigForLoginQuery): SELECT active_revision_id
//     on identity_provider_configs and provider_config_id, revision_id,
//     sealed_secret, configuration on identity_provider_config_revisions;
//   - the grant resolution joins (resolveOIDCGroupRolesQuery,
//     resolveOIDCRoleScopeTargetsQuery,
//     resolveOIDCRoleRepositoryTargetsQuery,
//     resolveIdentityAPITokenPermissionsQuery): SELECT-only over the
//     mapping, role, role-grant, scope-target, repo-target, tenant, and
//     workspace tables (refresh-only tables identity_external_subjects,
//     identity_users, and scope policy_revision_hash are excluded);
//   - callback browser-session creation (browser_sessions_schema.go
//     createBrowserSessionQuery): INSERT 26 / UPDATE 24 / SELECT 25 on
//     browser_sessions plus workspaces.policy_revision_hash;
//   - callback sign-in policy lookup and sticky SSO-admin verification
//     (identity_sign_in_policy_sql.go selectSignInPolicyQuery,
//     recordSSOAdminVerificationQuery): SELECT 10 / INSERT 4 / UPDATE 2 on
//     identity_sign_in_policies.
//
// Column level only, no table-level privilege, no DELETE. The role holds
// nothing on governance_audit_events, identity_external_subjects,
// identity_users, or the local credential, MFA, bootstrap, and token
// tables. %[1]s is the role. Any change here must change
// docs/decisions/auth-g7b-census.md in the same change.
const authG7bOAuthLoginGrants = `
GRANT INSERT (provider_config_id, tenant_id, provider_kind, provider_key_hash, status, issuer_hash,
  client_id_hash, created_at, updated_at) ON identity_provider_configs TO %[1]s;
GRANT INSERT (state_hash, nonce_hash, provider_config_id, tenant_id, workspace_id, redirect_uri_hash,
  return_to_path, issued_at, expires_at, consumed_at, created_at, updated_at) ON identity_oidc_login_states TO %[1]s;
GRANT INSERT (state_hash, provider_config_id, tenant_id, workspace_id, redirect_uri_hash,
  return_to_path, issued_at, expires_at, consumed_at, created_at, updated_at) ON identity_github_login_states TO %[1]s;
GRANT INSERT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids,
  allowed_repository_ids, allowed_permission_features, allowed_permission_data_classes,
  external_provider_config_id, external_subject_id_hash, external_auth_validated_at,
  external_auth_stale_after, external_group_hashes, issued_at, last_seen_at, idle_expires_at,
  absolute_expires_at, revoked_at, created_at, updated_at) ON browser_sessions TO %[1]s;
GRANT INSERT (tenant_id, sso_admin_verified_at, sso_admin_verified_provider_config_id,
  updated_at) ON identity_sign_in_policies TO %[1]s;
GRANT UPDATE (tenant_id, provider_kind, provider_key_hash, status, issuer_hash, client_id_hash,
  updated_at) ON identity_provider_configs TO %[1]s;
GRANT UPDATE (consumed_at, updated_at) ON identity_oidc_login_states TO %[1]s;
GRANT UPDATE (consumed_at, updated_at) ON identity_github_login_states TO %[1]s;
GRANT UPDATE (csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class, policy_revision_hash,
  role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids, allowed_repository_ids,
  allowed_permission_features, allowed_permission_data_classes, external_provider_config_id,
  external_subject_id_hash, external_auth_validated_at, external_auth_stale_after, external_group_hashes,
  issued_at, last_seen_at, idle_expires_at, absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT UPDATE (sso_admin_verified_at, sso_admin_verified_provider_config_id) ON identity_sign_in_policies TO %[1]s;
GRANT SELECT (provider_config_id, tenant_id, provider_kind, provider_key_hash, status, issuer_hash,
  client_id_hash, updated_at, tombstoned_at, active_revision_id) ON identity_provider_configs TO %[1]s;
GRANT SELECT (provider_config_id, revision_id, sealed_secret, configuration) ON identity_provider_config_revisions TO %[1]s;
GRANT SELECT (state_hash, nonce_hash, provider_config_id, tenant_id, workspace_id, redirect_uri_hash,
  return_to_path, issued_at, expires_at, consumed_at, updated_at) ON identity_oidc_login_states TO %[1]s;
GRANT SELECT (state_hash, provider_config_id, tenant_id, workspace_id, redirect_uri_hash,
  return_to_path, issued_at, expires_at, consumed_at, updated_at) ON identity_github_login_states TO %[1]s;
GRANT SELECT (provider_config_id, external_group_hash, tenant_id, workspace_id, role_id, status,
  policy_revision_hash, effective_at, expires_at, tombstoned_at) ON identity_provider_group_role_mappings TO %[1]s;
GRANT SELECT (role_id, tenant_id, status, tombstoned_at) ON identity_roles TO %[1]s;
GRANT SELECT (tenant_id, role_id, feature, data_class, status, tombstoned_at, effective_at,
  expires_at) ON identity_role_grants TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, role_id, scope_id, status, effective_at,
  expires_at, tombstoned_at) ON identity_role_scope_targets TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, role_id, repo_id, scope_id, status, effective_at, expires_at,
  tombstoned_at) ON identity_role_repository_targets TO %[1]s;
GRANT SELECT (tenant_id, status, tombstoned_at) ON tenants TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, status, tombstoned_at, policy_revision_hash) ON workspaces TO %[1]s;
GRANT SELECT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids,
  allowed_repository_ids, allowed_permission_features, allowed_permission_data_classes,
  external_provider_config_id, external_subject_id_hash, external_auth_validated_at,
  external_auth_stale_after, external_group_hashes, issued_at, last_seen_at, idle_expires_at,
  absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT SELECT (tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users,
  idle_timeout_seconds, absolute_timeout_seconds, sso_admin_verified_at,
  sso_admin_verified_provider_config_id, policy_revision_hash, updated_at) ON identity_sign_in_policies TO %[1]s;
`

// authG7bCensusInsertColumns is the census INSERT column privilege count.
const authG7bCensusInsertColumns = 62

// authG7bCensusUpdateColumns is the census UPDATE column privilege count.
const authG7bCensusUpdateColumns = 37

// authG7bCensusSelectColumns is the census SELECT column privilege count.
// The provider_configs and browser_sessions SELECT sets cover every column
// the ON CONFLICT DO UPDATE branches touch, plus active_revision_id,
// revision reads, role grants, workspaces.policy_revision_hash, and sign-in
// policy columns.
const authG7bCensusSelectColumns = 117

// authG7bCensusColumns is the census column privilege total (216).
const authG7bCensusColumns = authG7bCensusInsertColumns + authG7bCensusUpdateColumns + authG7bCensusSelectColumns

// authG7bCensusGrantLines is the number of column GRANT statements in
// authG7bOAuthLoginGrants.
const authG7bCensusGrantLines = 23

// G7b fixture identities (test-only, never production values).
const (
	// g7bSeedProvider is the DB-backed provider the fixture's group
	// mapping and external subject point at.
	g7bSeedProvider = "pc-g7b-seed"
	// g7bGroupHash is the external group resolving to r-reader.
	g7bGroupHash = "grp-g7b-eng"
	// g7bNow is truncated like seedG2's clock.
	g7bScope = "scope-g7b-read"
)

// g7bCreateOIDCState is the pinned OIDC state create statement (core
// storage/postgres/oidc_login_schema.go:createOIDCLoginStateQuery),
// verbatim, so the privilege census is proved on the library's own SQL
// text.
const g7bCreateOIDCState = `
WITH provider AS (
INSERT INTO identity_provider_configs (
    provider_config_id,
    tenant_id,
    provider_kind,
    provider_key_hash,
    status,
    issuer_hash,
    client_id_hash,
    created_at,
    updated_at
) VALUES ($3, $7, 'external_oidc', $4, 'active', $5, $6, $13, $13)
ON CONFLICT (provider_config_id) DO UPDATE
SET tenant_id = EXCLUDED.tenant_id,
    provider_kind = EXCLUDED.provider_kind,
    provider_key_hash = EXCLUDED.provider_key_hash,
    status = EXCLUDED.status,
    issuer_hash = EXCLUDED.issuer_hash,
    client_id_hash = EXCLUDED.client_id_hash,
    updated_at = EXCLUDED.updated_at
WHERE identity_provider_configs.tombstoned_at IS NULL
RETURNING provider_config_id
)
INSERT INTO identity_oidc_login_states (
    state_hash,
    nonce_hash,
    provider_config_id,
    tenant_id,
    workspace_id,
    redirect_uri_hash,
    return_to_path,
    issued_at,
    expires_at,
    consumed_at,
    created_at,
    updated_at
)
SELECT
    $1,
    $2,
    provider.provider_config_id,
    $7,
    $8,
    $9,
    NULLIF($10, ''),
    $11,
    $12,
    NULL,
    $13,
    $13
FROM provider
`

// g7bConsumeOIDCState is the pinned OIDC state consume statement (core
// storage/postgres/oidc_login_schema.go:consumeOIDCLoginStateQuery),
// verbatim.
const g7bConsumeOIDCState = `
UPDATE identity_oidc_login_states
SET consumed_at = $2,
    updated_at = $2
WHERE state_hash = $1
  AND consumed_at IS NULL
  AND expires_at > $2
RETURNING
    state_hash,
    nonce_hash,
    provider_config_id,
    tenant_id,
    workspace_id,
    redirect_uri_hash,
    COALESCE(return_to_path, ''),
    issued_at,
    expires_at,
    updated_at
`

// g7bCreateGitHubState is the pinned GitHub state create statement (core
// storage/postgres/github_login_schema.go:createGitHubLoginStateQuery),
// verbatim.
const g7bCreateGitHubState = `
WITH provider AS (
INSERT INTO identity_provider_configs (
    provider_config_id,
    tenant_id,
    provider_kind,
    provider_key_hash,
    status,
    issuer_hash,
    client_id_hash,
    created_at,
    updated_at
) VALUES ($2, $6, 'external_github', $3, 'active', $4, $5, $10, $10)
ON CONFLICT (provider_config_id) DO UPDATE
SET tenant_id = EXCLUDED.tenant_id,
    provider_kind = EXCLUDED.provider_kind,
    provider_key_hash = EXCLUDED.provider_key_hash,
    status = EXCLUDED.status,
    issuer_hash = EXCLUDED.issuer_hash,
    client_id_hash = EXCLUDED.client_id_hash,
    updated_at = EXCLUDED.updated_at
WHERE identity_provider_configs.tombstoned_at IS NULL
RETURNING provider_config_id
)
INSERT INTO identity_github_login_states (
    state_hash,
    provider_config_id,
    tenant_id,
    workspace_id,
    redirect_uri_hash,
    return_to_path,
    issued_at,
    expires_at,
    consumed_at,
    created_at,
    updated_at
)
SELECT
    $1,
    provider.provider_config_id,
    $6,
    $7,
    $8,
    NULLIF($9, ''),
    $10,
    $11,
    NULL,
    $10,
    $10
FROM provider
`

// g7bConsumeGitHubState is the pinned GitHub state consume statement
// (core
// storage/postgres/github_login_schema.go:consumeGitHubLoginStateQuery),
// verbatim.
const g7bConsumeGitHubState = `
UPDATE identity_github_login_states
SET consumed_at = $2,
    updated_at = $2
WHERE state_hash = $1
  AND consumed_at IS NULL
  AND expires_at > $2
RETURNING
    state_hash,
    provider_config_id,
    tenant_id,
    workspace_id,
    redirect_uri_hash,
    COALESCE(return_to_path, ''),
    issued_at,
    expires_at,
    updated_at
`

// g7bResolveGroupRoles is the pinned OIDC group-grant resolution
// statement (core
// storage/postgres/oidc_login_schema.go:resolveOIDCGroupRolesQuery),
// verbatim.
const g7bResolveGroupRoles = `
SELECT DISTINCT
    mapping.role_id,
    mapping.policy_revision_hash
FROM identity_provider_group_role_mappings mapping
JOIN identity_roles role
    ON role.tenant_id = mapping.tenant_id
   AND role.role_id = mapping.role_id
JOIN tenants ten ON ten.tenant_id = mapping.tenant_id
JOIN workspaces ws
    ON ws.tenant_id = mapping.tenant_id
   AND ws.workspace_id = mapping.workspace_id
WHERE mapping.tenant_id = $1
  AND mapping.workspace_id = $2
  AND mapping.provider_config_id = $3
  AND mapping.effective_at <= $4
  AND mapping.external_group_hash = ANY($5::text[])
  AND (mapping.expires_at IS NULL OR mapping.expires_at > $4)
  AND mapping.status = 'active'
  AND mapping.tombstoned_at IS NULL
  AND role.status = 'active'
  AND role.tombstoned_at IS NULL
  AND ten.status = 'active'
  AND ws.status = 'active'
  AND ten.tombstoned_at IS NULL
  AND ws.tombstoned_at IS NULL
ORDER BY mapping.role_id ASC
LIMIT $6
`

// g7bFixture is the G2 fixture plus the oauth_login role, its census
// grants, and the G7b seed rows.
type g7bFixture struct {
	*g2Fixture
	oauthRole string
	oauthDSN  string
	authRole  string
	authDSN   string
}

// newG7bFixture builds one G7b fixture database on ESHU_API_AUTH_G7B_PG_DSN
// with the oauth_login role holding exactly the census grants.
func newG7bFixture(t *testing.T) *g7bFixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG7bFixtureDSNEnv)
	f := &g7bFixture{
		g2Fixture: g2,
		oauthRole: authG7bOAuthLoginRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_"),
	}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.oauthRole, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.oauthRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.oauthRole)
	})
	f.oauthDSN = dsnWith(t, f.base, f.scratch, f.oauthRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG7bOAuthLoginGrants, f.oauthRole))
	// The cohesive AuthWrite login (#889): one pool serves session
	// resolution, prior waves, and this wave, so this role holds the
	// cumulative grant sets; the wave role above stays the pure
	// census role (its least privilege is pinned directly).
	f.authRole = "eshu_api_auth_" + strings.TrimPrefix(g2.sessRole, "g2sess_")
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.authRole, g2FixturePassword))
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.authRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.authRole)
	})
	f.authDSN = dsnWith(t, f.base, f.scratch, f.authRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG2SessionGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG3AdminReadGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG4SessionWriteGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG5aIdentityLoginGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG5bIdentityWriteGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG6aAdminWriteGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG6bProviderWriteGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG6cProviderReadGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG6dProviderProbeGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG7aSAMLLoginGrants, f.authRole))
	mustExec(t, f.owner, fmt.Sprintf(authG7bOAuthLoginGrants, f.authRole))
	seedG7b(t, f.owner)
	return f
}

// seedG7b adds the provider, group mapping, scope target, and external
// subject the grant-resolution probes read. The seeded mapping resolves
// g7bGroupHash to the G2 seed's r-reader in t-active/w-1.
func seedG7b(t *testing.T, db *sql.DB) {
	t.Helper()
	past := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	mustExec(t, db, `INSERT INTO identity_provider_configs (provider_config_id, tenant_id, provider_kind, provider_key_hash,
status, created_at, updated_at) VALUES ($1, 't-active', 'external_oidc', $2, 'active', $3, $3)`,
		g7bSeedProvider, g2Hash("key-"+g7bSeedProvider), past)
	mustExec(t, db, `INSERT INTO identity_provider_group_role_mappings (provider_config_id, external_group_hash, tenant_id,
workspace_id, role_id, status, mapping_source, policy_revision_hash, effective_at, expires_at, tombstoned_at, created_at,
updated_at) VALUES ($1, $2, 't-active', 'w-1', 'r-reader', 'active', 'test', 'sha256:5eed0e1a', $3, NULL, NULL, $3, $3)`,
		g7bSeedProvider, g7bGroupHash, past)
	mustExec(t, db, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
partition_key, observed_at, ingested_at, status) VALUES ($1, 'api', 'test', 'k', 'none', 'p', $2, $2, 'active')`, g7bScope, past)
	mustExec(t, db, `INSERT INTO identity_role_scope_targets (tenant_id, workspace_id, role_id, scope_id, status, grant_source,
policy_revision_hash, effective_at, expires_at, tombstoned_at, created_at, updated_at)
VALUES ('t-active', 'w-1', 'r-reader', $1, 'active', 'test', 'sha256:5eed0e1a', $2, NULL, NULL, $2, $2)`, g7bScope, past)
	mustExec(t, db, `INSERT INTO identity_external_subjects (external_identity_id, user_id, provider_config_id,
external_subject_id_hash, external_subject_kind, status, first_seen_at, last_seen_at, disabled_at, tombstoned_at)
VALUES ($1, 'u-1', $2, $3, 'oidc', 'active', $4, $4, NULL, NULL)`,
		"ext-g7b-1", g7bSeedProvider, g2Hash("ext-subject-1"), past)
}

// g7bRoleDB opens a handle logged in as the fixture's oauth_login role.
func g7bRoleDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open oauth role: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// g7bDenied requires stmt to fail with permission denied (42501): a wrong
// table or column name fails with a different code, so a typo cannot pass.
func g7bDenied(t *testing.T, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), stmt, args...)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("%.90q = %v, want permission denied (42501)", stmt, err)
	}
}

// g7bRoleDSNs returns two handles over the same database under the same
// oauth_login role: two replicas sharing one store, for the
// start-on-one-replica/callback-on-other contention leg.
func g7bRoleDSNs(t *testing.T, dsn string) (*sql.DB, *sql.DB) {
	t.Helper()
	return g7bRoleDB(t, dsn), g7bRoleDB(t, dsn)
}
