// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
)

// Auth-G5a fixture harness (eshu-hq/eshu-api#581). The TestFixture_AuthG5a*
// suites run only when ESHU_API_AUTH_G5A_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the
// auth-g5a-fixtures job, which fails on any skip.
//
// Each fixture builds the G2 fixture (pinned core DDL, the session and
// audit roles, the G2 seed) on that cluster, adds the G3 seed (a second
// tenant and a sign-in policy per tenant), the G5a rows below, and the
// identity_login login role with the census grants. The G5a routes write,
// so a differential pairs two such fixtures: the dest boot runs on one
// database over the real roles, the owner-backed reference mux
// (g2Reference) on the other, and every request runs once on each side in
// the same order, so both databases evolve alike.

// authG5aFixtureDSNEnv names the fixture cluster DSN.
const authG5aFixtureDSNEnv = "ESHU_API_AUTH_G5A_PG_DSN"

// authG5aIdentityLoginRole is the census role name (the deploy repo census
// script auth_g5a_identity_login_census.py, ROLE). The fixture suffixes it
// per run, as the earlier fixtures suffix theirs.
const authG5aIdentityLoginRole = "eshu_api_authlib_identity_login"

// authG5aIdentityLoginGrants is the identity_login role's grant set,
// ported column for column from the PRIVILEGES and TABLE_GRANTS maps of
// the deploy repo census script auth_g5a_identity_login_census.py (G5 L0a,
// eshu-hq/eshu-api#578: the single source for these grants;
// docs/decisions/auth-g5a-census.md). Column level except the one
// table-level DELETE on identity_local_auth_attempts (a successful login
// clears the lockout row). No SELECT on the bootstrap envelope key
// (key_id), no write on the identity, role, membership
// or invitation tables, nothing on identity_token_metadata, the
// provider-config tables, or governance_audit_events. %[1]s is the role.
// Any change here must diff against that census in the same change.
//
// Since coreserve v0.9.22 (core #12776) the first-login consume
// statement (core consumeBootstrapCredentialQuery) also seals
// setup_completed_at = COALESCE(setup_completed_at, $4). PostgreSQL checks
// SELECT on every column an UPDATE reads, WHERE clause and SET expressions
// included, so the role needs UPDATE and SELECT on setup_completed_at. At
// coreserve v0.9.24 (migration 533, core #12822/#13048) the consume
// predicate reads envelope_present — the STORED generated projection of
// sealed_credential <> ” — instead of the ciphertext column, so the role
// holds SELECT (envelope_present) and NO SELECT on sealed_credential: the
// login role can blank the envelope (UPDATE still names sealed_credential
// in its SET list) but can never read it. The narrowing is recorded in
// docs/decisions/auth-g5a-census.md and proven by the 42501 negative
// control in auth_g5a_fixture_grants_test.go.
const authG5aIdentityLoginGrants = `
GRANT INSERT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids,
  allowed_repository_ids, allowed_permission_features, allowed_permission_data_classes,
  external_provider_config_id, external_subject_id_hash, external_auth_validated_at,
  external_auth_stale_after, external_group_hashes, issued_at, last_seen_at, idle_expires_at,
  absolute_expires_at, revoked_at, created_at, updated_at) ON browser_sessions TO %[1]s;
GRANT INSERT (user_id, failed_attempts, locked_until, last_failed_at, updated_at) ON identity_local_auth_attempts TO %[1]s;
GRANT INSERT (credential_id, user_id, password_hash, password_algorithm, password_parameters_hash, status,
  created_at, rotated_at, expires_at, revoked_at, must_change_password) ON identity_local_credentials TO %[1]s;
GRANT INSERT (factor_id, user_id, factor_kind, status, secret_credential_handle, public_key_hash, created_at,
  verified_at, last_used_at, revoked_at) ON identity_mfa_factors TO %[1]s;
GRANT UPDATE (csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class, policy_revision_hash,
  role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids, allowed_repository_ids,
  allowed_permission_features, allowed_permission_data_classes, external_provider_config_id,
  external_subject_id_hash, external_auth_validated_at, external_auth_stale_after, external_group_hashes,
  issued_at, last_seen_at, idle_expires_at, absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT UPDATE (sealed_credential, consumed_at, setup_completed_at) ON identity_bootstrap_credentials TO %[1]s;
GRANT UPDATE (used_at, updated_at) ON identity_break_glass_windows TO %[1]s;
GRANT UPDATE (failed_attempts, locked_until, last_failed_at, updated_at) ON identity_local_auth_attempts TO %[1]s;
GRANT UPDATE (status, revoked_at) ON identity_local_credentials TO %[1]s;
GRANT UPDATE (status, verified_at, last_used_at) ON identity_mfa_factors TO %[1]s;
GRANT UPDATE (status, used_at) ON identity_mfa_recovery_codes TO %[1]s;
GRANT SELECT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids,
  allowed_repository_ids, allowed_permission_features, allowed_permission_data_classes,
  external_provider_config_id, external_subject_id_hash, external_auth_validated_at,
  external_auth_stale_after, external_group_hashes, issued_at, last_seen_at, idle_expires_at,
  absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, subject_id_hash, consumed_at, envelope_present,
  setup_completed_at) ON identity_bootstrap_credentials TO %[1]s;
GRANT SELECT (break_glass_code_hash, expires_at, enabled_at, status, disabled_at, used_at, tenant_id,
  workspace_id, subject_id_hash, policy_revision_hash) ON identity_break_glass_windows TO %[1]s;
GRANT SELECT (user_id, failed_attempts, locked_until, last_failed_at, updated_at) ON identity_local_auth_attempts TO %[1]s;
GRANT SELECT (user_id, password_hash, status, revoked_at, rotated_at, must_change_password) ON identity_local_credentials TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, role_id, status, tombstoned_at, effective_at, expires_at) ON identity_membership_roles TO %[1]s;
GRANT SELECT (factor_id, user_id, factor_kind, status, revoked_at, created_at, secret_credential_handle) ON identity_mfa_factors TO %[1]s;
GRANT SELECT (user_id, recovery_code_hash, status, used_at, revoked_at) ON identity_mfa_recovery_codes TO %[1]s;
GRANT SELECT (tenant_id, role_id, status, tombstoned_at, effective_at, expires_at, feature, data_class) ON identity_role_grants TO %[1]s;
GRANT SELECT (tenant_id, role_id, status, tombstoned_at) ON identity_roles TO %[1]s;
GRANT SELECT (tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds,
  absolute_timeout_seconds, sso_admin_verified_at, sso_admin_verified_provider_config_id, policy_revision_hash,
  updated_at) ON identity_sign_in_policies TO %[1]s;
GRANT SELECT (user_id, tenant_id, workspace_id, policy_revision_hash, status, disabled_at, tombstoned_at,
  effective_at, expires_at) ON identity_tenant_memberships TO %[1]s;
GRANT SELECT (user_id, subject_id_hash, status, disabled_at, tombstoned_at) ON identity_users TO %[1]s;
GRANT SELECT (tenant_id, status, tombstoned_at) ON tenants TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, status, tombstoned_at, policy_revision_hash) ON workspaces TO %[1]s;
GRANT DELETE ON identity_local_auth_attempts TO %[1]s;
`

// The census grant counts: 52 INSERT, 40 UPDATE and 116 SELECT column
// privileges (208) on 26 column GRANT lines, and one table-level DELETE.
const (
	authG5aCensusColumns    = 208
	authG5aCensusGrantLines = 26
)

// G5a fixture credentials (test-only). Every seeded local user lives in
// t-active/w-1 and logs in with g5aPassword, whose bcrypt hash is stored
// at the production cost (bcrypt.DefaultCost, 10, as the wiring hashes).
// The login id is the subject: subject_id_hash = g2Hash(login id).
const (
	g5aPassword     = "g5a-fixture-password"
	g5aPasswordHash = "$2a$10$v/kbvplVIBqzHTl6KtA4muGwrAz..C6UbH9ZOChtDlf3DD/L4DeEi" // #nosec G101 -- bcrypt of the test-only g5aPassword.
	g5aNewPassword  = "g5a-fixture-rotated-password"

	g5aUser         = "g5a-user"
	g5aAdmin        = "g5a-admin"
	g5aLocked       = "g5a-locked"
	g5aDisabled     = "g5a-disabled"
	g5aMustChange   = "g5a-mustchange"
	g5aRotate       = "g5a-rotate"
	g5aBoot         = "g5a-boot"
	g5aTOTPAdmin    = "g5a-totp-admin"
	g5aRaceLock     = "g5a-race-lock"
	g5aRaceRecovery = "g5a-race-recovery"
	g5aRaceRotate   = "g5a-race-rotate"
	g5aLockout      = "g5a-lockout"
	g5aRYW          = "g5a-ryw"

	// g5aCookieTOTP is a seeded all-scopes session of g5aTOTPAdmin.
	g5aCookieTOTP = "g5a-cookie-totp-admin"
	// g5aRaceRecoveryCode is the one recovery code of g5aRaceRecovery.
	g5aRaceRecoveryCode = "g5a-race-rc"
)

// g5aBreakGlassCodes are the seeded break-glass windows: live ones for the
// differential, the contention race, and read-your-writes, and one already
// expired.
var g5aBreakGlassCodes = struct{ diff, race, ryw, expired string }{
	"g5a-bg-diff", "g5a-bg-race", "g5a-bg-ryw", "g5a-bg-expired",
}

// g5aAdminRecoveryCodes are g5aAdmin's seeded one-time recovery codes.
var g5aAdminRecoveryCodes = []string{"g5a-rc-1", "g5a-rc-2", "g5a-rc-3"}

// g5aFixture is the G2 fixture plus the G3 seed, the G5a rows, and the
// identity_login role.
type g5aFixture struct {
	*g2Fixture
	loginRole string
	loginDSN  string
	authRole  string
	authDSN   string
}

// newG5aFixture builds one G5a fixture database on ESHU_API_AUTH_G5A_PG_DSN.
func newG5aFixture(t *testing.T) *g5aFixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG5aFixtureDSNEnv)
	f := &g5aFixture{g2Fixture: g2, loginRole: authG5aIdentityLoginRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_")}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.loginRole, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.loginRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.loginRole)
	})
	f.loginDSN = dsnWith(t, f.base, f.scratch, f.loginRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG5aIdentityLoginGrants, f.loginRole))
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
	seedG3(t, f.owner)
	seedG5a(t, f.owner)
	return f
}

// g5aSeedUser is one seeded local user.
type g5aSeedUser struct {
	login      string
	admin      bool
	status     string
	mustChange bool
}

// seedG5a adds the G5a rows: the local users with their credentials,
// memberships, and roles; the admin MFA factors and recovery codes; a
// locked user; the bootstrap envelope of g5aBoot; the break-glass windows;
// and a session for the TOTP admin.
func seedG5a(t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	mustExec(t, db, `INSERT INTO identity_roles (tenant_id, role_id, role_key_hash, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-active', 'owner', 'rk-owner', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	users := []g5aSeedUser{
		{login: g5aUser},
		{login: g5aAdmin, admin: true},
		{login: g5aLocked},
		{login: g5aDisabled, status: "disabled"},
		{login: g5aMustChange, mustChange: true},
		{login: g5aRotate},
		{login: g5aBoot},
		{login: g5aTOTPAdmin, admin: true},
		{login: g5aRaceLock},
		{login: g5aRaceRecovery, admin: true},
		{login: g5aRaceRotate},
		{login: g5aLockout},
		{login: g5aRYW},
	}
	for _, u := range users {
		seedG5aUser(t, db, u, past)
	}
	for _, admin := range []struct {
		login string
		codes []string
	}{{g5aAdmin, g5aAdminRecoveryCodes}, {g5aRaceRecovery, []string{g5aRaceRecoveryCode}}} {
		factor := "f-" + admin.login
		mustExec(t, db, `INSERT INTO identity_mfa_factors (factor_id, user_id, factor_kind, status, created_at)
VALUES ($1, $2, 'recovery_code', 'active', $3)`, factor, "u-"+admin.login, past)
		for _, code := range admin.codes {
			mustExec(t, db, `INSERT INTO identity_mfa_recovery_codes (user_id, factor_id, recovery_code_hash, status, created_at)
VALUES ($1, $2, $3, 'active', $4)`, "u-"+admin.login, factor, g2Hash(code), past)
		}
	}
	mustExec(t, db, `INSERT INTO identity_local_auth_attempts (user_id, failed_attempts, locked_until, last_failed_at, updated_at)
VALUES ($1, 5, $2, $3, $3)`, "u-"+g5aLocked, future, past)
	mustExec(t, db, `INSERT INTO identity_bootstrap_credentials (tenant_id, workspace_id, subject_id_hash, username_hash,
sealed_credential, key_id, generated_at) VALUES ('t-active', 'w-1', $1, $2, 'ESK1.g5a-fixture-envelope', 'k-g5a', $3)`,
		g2Hash(g5aBoot), g2Hash("username-"+g5aBoot), past)
	for _, w := range []struct {
		code    string
		expires time.Time
	}{
		{g5aBreakGlassCodes.diff, future},
		{g5aBreakGlassCodes.race, future},
		{g5aBreakGlassCodes.ryw, future},
		{g5aBreakGlassCodes.expired, past.Add(30 * time.Minute)},
	} {
		mustExec(t, db, `INSERT INTO identity_break_glass_windows (recovery_id, tenant_id, workspace_id, subject_id_hash,
break_glass_code_hash, status, reason_code, policy_revision_hash, enabled_at, expires_at, created_at, updated_at)
VALUES ($1, 't-active', 'w-1', $2, $3, 'active', 'operator_recovery', 'sha256:5eed0e1a', $4, $5, $4, $4)`,
			"rec-"+w.code, g2Hash(g5aAdmin), g2Hash(w.code), past, w.expires)
	}
	mustExec(t, db, `INSERT INTO browser_sessions (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash,
subject_class, policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_permission_features, issued_at,
last_seen_at, idle_expires_at, absolute_expires_at, created_at, updated_at)
VALUES ($1, $2, 't-active', 'w-1', $3, 'local_user', 'sha256:5eed0e1a', '["owner"]', true, false, '[]', $4, $4, $5, $6, $4, $4)`,
		g2Hash(g5aCookieTOTP), g2Hash("csrf-"+g5aCookieTOTP), g2Hash(g5aTOTPAdmin), past, future, future.Add(24*time.Hour))
}

// seedG5aUser writes one local user: the identity row, an active bcrypt
// credential, an active t-active/w-1 membership, and the owner role (admin)
// or the G2 reader role.
func seedG5aUser(t *testing.T, db *sql.DB, u g5aSeedUser, at time.Time) {
	t.Helper()
	id, status := "u-"+u.login, u.status
	if status == "" {
		status = "active"
	}
	var disabled any
	if status != "active" {
		disabled = at
	}
	mustExec(t, db, `INSERT INTO identity_users (user_id, subject_id_hash, status, created_at, updated_at, disabled_at)
VALUES ($1, $2, $3, $4, $4, $5)`, id, g2Hash(u.login), status, at, disabled)
	mustExec(t, db, `INSERT INTO identity_local_credentials (credential_id, user_id, password_hash, password_algorithm,
password_parameters_hash, status, created_at, rotated_at, must_change_password)
VALUES ($1, $2, $3, 'bcrypt', $4, 'active', $5, $5, $6)`, "cred-"+u.login, id, g5aPasswordHash, g2Hash("bcrypt"), at, u.mustChange)
	mustExec(t, db, `INSERT INTO identity_tenant_memberships (tenant_id, workspace_id, user_id, status, membership_source,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-active', 'w-1', $1, 'active', 'local', 'sha256:5eed0e1a', $2, $2, $2)`, id, at)
	role := "r-reader"
	if u.admin {
		role = "owner"
	}
	mustExec(t, db, `INSERT INTO identity_membership_roles (tenant_id, workspace_id, user_id, role_id, assignment_source, status,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-active', 'w-1', $1, $2, 'local', 'active', 'sha256:5eed0e1a', $3, $3, $3)`,
		id, role, at)
}

// g5aFixtureEnv is the dest environment: the G2 environment plus the
// identity_login DSN.
func g5aFixtureEnv(t *testing.T, f *g5aFixture) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g5aDest boots one dest replica the production way and returns its
// handler, its library holder, and its pools.
func g5aDest(t *testing.T, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g5a == nil {
		t.Fatal("dest boot did not mount the G5a library")
	}
	return srv.Handler(""), lib, pools
}

// g5aPair is one differential: the dest boot over fixture dest and the
// owner-backed reference mux over fixture ref.
type g5aPair struct {
	dest, ref   *g5aFixture
	destH, refH http.Handler
	lib         *libraryAuth
	pools       *authPools
}

// newG5aPair builds two identical fixtures and both sides.
func newG5aPair(t *testing.T) *g5aPair {
	t.Helper()
	p := &g5aPair{dest: newG5aFixture(t), ref: newG5aFixture(t)}
	p.destH, p.lib, p.pools = g5aDest(t, g5aFixtureEnv(t, p.dest))
	p.refH = g2Reference(t, p.ref.owner, g5aFixtureEnv(t, p.ref))
	return p
}
