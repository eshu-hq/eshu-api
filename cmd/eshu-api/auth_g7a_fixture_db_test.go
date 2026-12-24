// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
)

// Auth-G7a fixture harness (eshu-hq/eshu-api#606). The TestFixture_AuthG7a*
// suites run only when ESHU_API_AUTH_G7A_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g7a-fixtures
// job, which fails on any skip.
//
// Each fixture builds the G2 fixture (pinned core DDL, the session and
// audit roles, the G2 seed) on that cluster, adds the G3 seed (a second
// tenant with its own admin, and a sign-in policy per tenant), the G7a
// rows below (the active SAML provider config and two external subjects),
// and the saml_login login role with the census grants. The SAML routes
// write (AuthnRequest rows, replay keys, sessions), so a differential pairs
// two such fixtures: the dest boot runs on one database over the real
// roles, the owner-backed reference mux (g2Reference) on the other, both
// reading the same SAML environment, which a test IdP (auth_g7a_idp_test.go)
// signs assertions for.

// authG7aFixtureDSNEnv names the fixture cluster DSN.
const authG7aFixtureDSNEnv = "ESHU_API_AUTH_G7A_PG_DSN"

// authG7aSAMLLoginRole is the census role name (G6/G7 ruling section 2).
// The fixture suffixes it per run so reruns and a crashed run's leftover
// never collide.
const authG7aSAMLLoginRole = "eshu_api_authlib_saml_login"

// authG7aSAMLLoginGrants is the saml_login role's grant set, derived column
// for column from the pinned SQL (core storage/postgres/saml_sso.go:273-333,
// identity_saml_sql.go:14-102, identity_saml_login_reads.go:29-45,
// identity_local_sql.go:294-320, identity_api_tokens_sql.go:124-142, and
// the browser-session create the ACS runs, browser_sessions_schema.go) and
// proven on PostgreSQL 18 by TestFixture_AuthG7a*
// (docs/decisions/auth-g7a-census.md, the single record of these grants),
// grouped INSERT, UPDATE, then SELECT. Column level only, no table-level
// privilege, no DELETE. The role writes only the two SAML ledgers and
// browser_sessions; every identity table is SELECT-only, and it holds
// nothing on governance_audit_events. %[1]s is the role. Any change here
// must change the census in the same change.
const authG7aSAMLLoginGrants = `
GRANT INSERT (provider_config_id, request_id_hash, relay_state_hash, return_to_path, status, issued_at, expires_at,
  created_at, updated_at) ON identity_saml_authn_requests TO %[1]s;
GRANT INSERT (provider_config_id, replay_hash, status, observed_at, expires_at) ON identity_saml_replay_keys TO %[1]s;
GRANT INSERT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids,
  allowed_repository_ids, allowed_permission_features, allowed_permission_data_classes,
  external_provider_config_id, external_subject_id_hash, external_auth_validated_at,
  external_auth_stale_after, external_group_hashes, issued_at, last_seen_at, idle_expires_at,
  absolute_expires_at, revoked_at, created_at, updated_at) ON browser_sessions TO %[1]s;
GRANT UPDATE (status, consumed_at, updated_at) ON identity_saml_authn_requests TO %[1]s;
GRANT UPDATE (csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class, policy_revision_hash,
  role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids, allowed_repository_ids,
  allowed_permission_features, allowed_permission_data_classes, external_provider_config_id,
  external_subject_id_hash, external_auth_validated_at, external_auth_stale_after, external_group_hashes,
  issued_at, last_seen_at, idle_expires_at, absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT SELECT (provider_config_id, request_id_hash, relay_state_hash, status, consumed_at, expires_at, return_to_path)
  ON identity_saml_authn_requests TO %[1]s;
GRANT SELECT (provider_config_id, replay_hash) ON identity_saml_replay_keys TO %[1]s;
GRANT SELECT (provider_config_id, tenant_id, provider_kind, status, tombstoned_at, active_revision_id)
  ON identity_provider_configs TO %[1]s;
GRANT SELECT (provider_config_id, revision_id, sealed_secret, configuration) ON identity_provider_config_revisions TO %[1]s;
GRANT SELECT (external_identity_id, user_id, provider_config_id, external_subject_id_hash, group_claims_hash, status,
  disabled_at, tombstoned_at) ON identity_external_subjects TO %[1]s;
GRANT SELECT (user_id, subject_id_hash, status, disabled_at, tombstoned_at) ON identity_users TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, policy_revision_hash, status, disabled_at, tombstoned_at, effective_at,
  expires_at) ON identity_tenant_memberships TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, role_id, status, tombstoned_at, effective_at, expires_at)
  ON identity_membership_roles TO %[1]s;
GRANT SELECT (tenant_id, role_id, status, tombstoned_at) ON identity_roles TO %[1]s;
GRANT SELECT (tenant_id, role_id, feature, data_class, status, tombstoned_at, effective_at, expires_at)
  ON identity_role_grants TO %[1]s;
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

// authG7aCensusColumns is the census column privilege count: 40 INSERT,
// 27 UPDATE and 104 SELECT.
const authG7aCensusColumns = 171

// authG7aCensusGrantLines is the number of column GRANT statements in
// authG7aSAMLLoginGrants.
const authG7aCensusGrantLines = 19

// G7a fixture identities (test-only, never production values).
const (
	// g7aAdminUser holds tenant_admin in t-active/w-1: an all-scopes
	// SAML session.
	g7aAdminUser = "u-g7a-admin"
	// g7aReturnTo is the console path a login start carries; the ACS then
	// answers the 303 to it instead of the 201 JSON session.
	g7aReturnTo = "/console/g7a-landing"
)

// g7aStableHash is core's samlauth stableHash (core samlauth/hash.go): a
// sha256 over the NUL-terminated parts, with the sha256: prefix.
func g7aStableHash(parts ...string) string {
	sum := sha256.New()
	for _, part := range parts {
		_, _ = sum.Write([]byte(part))
		_, _ = sum.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(sum.Sum(nil))
}

// g7aSubjectHash is the external subject hash the library derives for a
// NameID under the provider's default hash scope (its provider_config_id;
// core samlauth/claims.go NormalizeClaims).
func g7aSubjectHash(nameID string) string { return g7aStableHash("saml-subject", g7aProvider, nameID) }

// g7aGroupHash is the group claim hash with no group attributes mapped.
func g7aGroupHash() string { return g7aStableHash("saml-groups", g7aProvider) }

// g7aFixture is the G2 fixture plus the G3 seed, the G7a rows, and the
// saml_login role.
type g7aFixture struct {
	*g2Fixture
	slRole   string
	slDSN    string
	authRole string
	authDSN  string
}

// newG7aFixture builds one G7a fixture database on ESHU_API_AUTH_G7A_PG_DSN.
func newG7aFixture(t *testing.T) *g7aFixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG7aFixtureDSNEnv)
	f := &g7aFixture{g2Fixture: g2, slRole: authG7aSAMLLoginRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_")}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.slRole, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.slRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.slRole)
	})
	f.slDSN = dsnWith(t, f.base, f.scratch, f.slRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG7aSAMLLoginGrants, f.slRole))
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
	seedG3(t, f.owner)
	seedG7a(t, f.owner)
	return f
}

// seedG7a adds the SAML rows: the env provider's active config row in
// t-active (kind external_saml, no revision: an env provider carries its
// metadata in the environment), a tenant_admin membership for the admin
// user, and two external subjects (the admin, and the reader mapped to the
// seeded u-1, whose r-reader grant makes a permission-catalog session).
func seedG7a(t *testing.T, db *sql.DB) {
	t.Helper()
	past := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	mustExec(t, db, `INSERT INTO identity_provider_configs (provider_config_id, tenant_id, provider_kind, provider_key_hash, status,
created_at, updated_at) VALUES ($1, 't-active', 'external_saml', $2, 'active', $3, $3)`, g7aProvider, g2Hash("key-"+g7aProvider), past)
	mustExec(t, db, `INSERT INTO identity_users (user_id, subject_id_hash, status, created_at, updated_at)
VALUES ($1, $2, 'active', $3, $3)`, g7aAdminUser, g2Hash("subject-"+g7aAdminUser), past)
	mustExec(t, db, `INSERT INTO identity_tenant_memberships (tenant_id, workspace_id, user_id, status, membership_source,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-active', 'w-1', $1, 'active', 'saml', 'sha256:5eed0e1a', $2, $2, $2)`,
		g7aAdminUser, past)
	mustExec(t, db, `INSERT INTO identity_roles (tenant_id, role_id, role_key_hash, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-active', 'tenant_admin', 'rk-tenant-admin', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_membership_roles (tenant_id, workspace_id, user_id, role_id, assignment_source, status,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-active', 'w-1', $1, 'tenant_admin', 'saml', 'active', 'sha256:5eed0e1a', $2, $2, $2)`,
		g7aAdminUser, past)
	for _, s := range []struct{ id, user, nameID string }{
		{"ext-g7a-admin", g7aAdminUser, g7aNameAdmin},
		{"ext-g7a-reader", "u-1", g7aNameReader},
	} {
		mustExec(t, db, `INSERT INTO identity_external_subjects (external_identity_id, user_id, provider_config_id, external_subject_id_hash,
external_subject_kind, status, group_claims_hash, first_seen_at, last_seen_at) VALUES ($1, $2, $3, $4, 'saml_name_id', 'active', $5, $6, $6)`,
			s.id, s.user, g7aProvider, g7aSubjectHash(s.nameID), g7aGroupHash(), past)
	}
}

// g7aFixtureEnv is the dest environment: the G2 environment, the IdP's
// SAML environment, and AuthWrite pointed at the cohesive auth role (#889).
func g7aFixtureEnv(t *testing.T, f *g7aFixture, idp *g7aIdP) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	maps.Copy(env, idp.env())
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g7aDest boots one dest replica the production way and returns its
// handler, its library holder, and its pools.
func g7aDest(t *testing.T, core string, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	return g7aDestLog(t, core, env, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// g7aDestLog is g7aDest with the boot and request log sent to log.
func g7aDestLog(t *testing.T, core string, env map[string]string, log *slog.Logger) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey).WithTelemetry(api.NewTelemetry(log))
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, log)
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g7a == nil {
		t.Fatal("dest boot did not mount the G7a library")
	}
	return srv.Handler(""), lib, pools
}

// g7aPair is one differential: the dest boot over fixture dest and the
// owner-backed reference mux over fixture ref, both on one IdP.
type g7aPair struct {
	dest, ref   *g7aFixture
	idp         *g7aIdP
	destH, refH http.Handler
	lib         *libraryAuth
	pools       *authPools
}

// newG7aPair builds two identical fixtures and both sides.
func newG7aPair(t *testing.T, core string) *g7aPair {
	t.Helper()
	p := &g7aPair{dest: newG7aFixture(t), ref: newG7aFixture(t), idp: newG7aIdP(t)}
	p.destH, p.lib, p.pools = g7aDest(t, core, g7aFixtureEnv(t, p.dest, p.idp))
	p.refH = g2Reference(t, p.ref.owner, g7aFixtureEnv(t, p.ref, p.idp))
	return p
}
