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

// Auth-G4 fixture harness (eshu-hq/eshu-api#569). The TestFixture_AuthG4*
// suites run only when ESHU_API_AUTH_G4_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g4-fixtures
// job, which fails on any skip.
//
// Each fixture builds the G2 fixture (pinned core DDL, the session and
// audit roles, the G2 seed) on that cluster, adds the G3 seed (a second
// tenant t-xtn and a sign-in policy per tenant whose timeouts differ from
// core's defaults), the G4 rows below, and the session_write login role
// with the census grants. The G4 routes write, so a differential pairs two
// such fixtures: the dest boot runs on one database over the real roles,
// the owner-backed reference mux (g2Reference) on the other, and every
// request runs once on each side in the same order, so both databases
// evolve alike.

// authG4FixtureDSNEnv names the fixture cluster DSN.
const authG4FixtureDSNEnv = "ESHU_API_AUTH_G4_PG_DSN"

// authG4SessionWriteRole is the census role name (iac
// scripts/auth_g4_session_write_census.py ROLE). The fixture suffixes it
// per run, as the G2 and G3 fixtures suffix theirs, so reruns on one
// cluster and a crashed run's leftover never collide.
const authG4SessionWriteRole = "eshu_api_authlib_session_write"

// authG4SessionWriteGrants is the session_write role's grant set, ported
// column for column, in census order, from the grants map of the iac
// census scripts/auth_g4_session_write_census.py (eshu-hq/eshu-api#567,
// boatsgroup/iac-eks-eshu#829: the single source for these grants;
// docs/decisions/auth-g4-census.md). Column level only: no DELETE, no
// table-level grant, no write on identity_sign_in_policies, never SELECT
// on identity_token_metadata.token_hash, nothing on
// governance_audit_events. %s is the role. Any change here must diff
// against that census in the same change.
//
// Amended at coreserve v0.9.22 (core #12783): a GitHub or OIDC browser
// session creating or rotating its own personal token makes its subject
// durable first (EnsureExternalIdentityUser), on this pool. That inserts
// identity_users (never a local credential; the user_id read on
// identity_local_credentials only checks for one), upserts the tenant
// membership and the synced role assignments (ON CONFLICT DO UPDATE, so
// the EXCLUDED-read and arbiter columns need SELECT), and checks the
// session's roles against identity_roles. Still no DELETE, no UPDATE on
// identity_users, and nothing on identity_local_credentials beyond
// user_id. TestFixture_AuthG4ExternalSSOTokenProvision proves each grant:
// without them the dest answers 500 (42501) where the reference answers
// 201.
//
// Amended at coreserve v0.9.29 (core #13204, M2):
// SwitchBrowserSessionWorkspace now requires a live tenant_scope_grants
// row for the target workspace and session subject_class, reading only
// (effective_at, expires_at, subject_class, tenant_id, tombstoned_at,
// workspace_id). No write privilege and no other column on
// tenant_scope_grants is granted.
const authG4SessionWriteGrants = `
GRANT INSERT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids,
  allowed_repository_ids, allowed_permission_features, allowed_permission_data_classes,
  external_provider_config_id, external_subject_id_hash, external_auth_validated_at,
  external_auth_stale_after, external_group_hashes, issued_at, last_seen_at, idle_expires_at,
  absolute_expires_at, revoked_at, created_at, updated_at) ON browser_sessions TO %[1]s;
GRANT INSERT (tenant_id, workspace_id, user_id, role_id, assignment_source, status, policy_revision_hash,
  effective_at, expires_at, tombstoned_at, created_at, updated_at) ON identity_membership_roles TO %[1]s;
GRANT INSERT (tenant_id, workspace_id, user_id, status, membership_source, policy_revision_hash, effective_at,
  expires_at, disabled_at, tombstoned_at, created_at, updated_at) ON identity_tenant_memberships TO %[1]s;
GRANT INSERT (token_id, token_hash, token_class, tenant_id, workspace_id, user_id, service_principal_id,
  status, display_handle_hash, display_label, policy_revision_hash, issued_at, expires_at, revoked_at,
  last_used_at, created_at, updated_at) ON identity_token_metadata TO %[1]s;
GRANT INSERT (user_id, subject_id_hash, status, profile_handle_hash, created_at, updated_at, disabled_at,
  tombstoned_at) ON identity_users TO %[1]s;
GRANT UPDATE (csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class, policy_revision_hash,
  role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids, allowed_repository_ids,
  allowed_permission_features, allowed_permission_data_classes, external_provider_config_id,
  external_subject_id_hash, external_auth_validated_at, external_auth_stale_after, external_group_hashes,
  issued_at, last_seen_at, idle_expires_at, absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT UPDATE (status, assignment_source, policy_revision_hash, tombstoned_at, updated_at) ON identity_membership_roles TO %[1]s;
GRANT UPDATE (policy_revision_hash, updated_at) ON identity_tenant_memberships TO %[1]s;
GRANT UPDATE (status, revoked_at, updated_at) ON identity_token_metadata TO %[1]s;
GRANT SELECT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids,
  allowed_repository_ids, allowed_permission_features, allowed_permission_data_classes,
  external_provider_config_id, external_subject_id_hash, external_auth_validated_at,
  external_auth_stale_after, external_group_hashes, issued_at, last_seen_at, idle_expires_at,
  absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT SELECT (user_id) ON identity_local_credentials TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, role_id, assignment_source, status, tombstoned_at,
  effective_at, expires_at, policy_revision_hash, updated_at) ON identity_membership_roles TO %[1]s;
GRANT SELECT (tenant_id, role_id, status, tombstoned_at) ON identity_roles TO %[1]s;
GRANT SELECT (service_principal_id, tenant_id, workspace_id, owner_user_id, status, disabled_at, tombstoned_at) ON identity_service_principals TO %[1]s;
GRANT SELECT (tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users,
  idle_timeout_seconds, absolute_timeout_seconds, sso_admin_verified_at,
  sso_admin_verified_provider_config_id, policy_revision_hash, updated_at) ON identity_sign_in_policies TO %[1]s;
GRANT SELECT (user_id, tenant_id, workspace_id, status, disabled_at, tombstoned_at, effective_at, expires_at,
  policy_revision_hash, updated_at) ON identity_tenant_memberships TO %[1]s;
GRANT SELECT (token_id, token_class, tenant_id, workspace_id, user_id, service_principal_id, status,
  display_handle_hash, display_label, policy_revision_hash, issued_at, expires_at, revoked_at) ON identity_token_metadata TO %[1]s;
GRANT SELECT (user_id, subject_id_hash, status, disabled_at, tombstoned_at) ON identity_users TO %[1]s;
GRANT SELECT (effective_at, expires_at, subject_class, tenant_id, tombstoned_at, workspace_id) ON tenant_scope_grants TO %[1]s;
GRANT SELECT (tenant_id, status, tombstoned_at) ON tenants TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, status, tombstoned_at, policy_revision_hash) ON workspaces TO %[1]s;
`

// authG4CensusColumns is the census grant count: 75 INSERT, 34 UPDATE and
// 100 SELECT column privileges (146 before v0.9.22, 203 before v0.9.29).
const authG4CensusColumns = 209

// G4 fixture credentials and rows (test-only). Every session below is an
// all-scopes local_user session of u-1 in t-active/w-1 whose CSRF secret is
// "csrf-" plus the cookie value, like the G2 seed.
const (
	g4CookieSwitchRace = "g4-cookie-switch-race"
	g4CookieLogoutRace = "g4-cookie-logout-race"
	g4TokenRevoke      = "tok-g4-revoke"
	g4TokenRotate      = "tok-g4-rotate"
	g4TokenRaceRotate  = "tok-g4-race-rotate"
	g4TokenRaceRevoke  = "tok-g4-race-revoke"
	g4TokenRaceBoth    = "tok-g4-race-both"
	// g4PolicyW2 is the policy revision of t-active/w-2, distinct from
	// w-1's, so a mixed switch shows.
	g4PolicyW2 = "sha256:w2policy"
)

// g4Fixture is the G2 fixture plus the G3 seed, the G4 rows, the
// session_write role, and the cohesive auth role (#889): the single
// login the dest boot opens as AuthWrite, holding session reads,
// admin reads, and session writes. swRole stays the pure census
// role (pinned by TestFixture_AuthG4NegativeGrants directly).
type g4Fixture struct {
	*g2Fixture
	swRole   string
	swDSN    string
	authRole string
	authDSN  string
}

// newG4Fixture builds one G4 fixture database on ESHU_API_AUTH_G4_PG_DSN.
func newG4Fixture(t *testing.T) *g4Fixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG4FixtureDSNEnv)
	f := &g4Fixture{g2Fixture: g2, swRole: authG4SessionWriteRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_")}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.swRole, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.swRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.swRole)
	})
	f.swDSN = dsnWith(t, f.base, f.scratch, f.swRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG4SessionWriteGrants, f.swRole))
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
	seedG3(t, f.owner)
	seedG4(t, f.owner)
	return f
}

// seedG4 adds the G4 rows: a second active workspace in t-active, live
// tenant_scope_grants rows for t-active/w-1 and t-active/w-2 (required by
// SwitchBrowserSessionWorkspace since coreserve v0.9.29, core #13204 M2),
// two sessions for the contention fixture, and five personal tokens of u-1.
func seedG4(t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	mustExec(t, db, `INSERT INTO workspaces (tenant_id, workspace_id, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-active', 'w-2', 'active', $1, $2, $2)`, g4PolicyW2, past)
	mustExec(t, db, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key,
collector_kind, partition_key, observed_at, ingested_at, status)
VALUES ('scope-g4', 'repository', 'git', 'g4-fixture', 'git', 'g4-fixture', $1, $1, 'active')`, past)
	for _, ws := range []struct{ id, policy string }{{"w-1", "sha256:5eed0e1a"}, {"w-2", g4PolicyW2}} {
		mustExec(t, db, `INSERT INTO tenant_scope_grants (tenant_id, workspace_id, scope_id, subject_class,
grant_source, policy_revision_hash, effective_at, created_at, updated_at)
VALUES ('t-active', $1, 'scope-g4', 'local_user', 'fixture', $2, $3, $3, $3)`, ws.id, ws.policy, past)
	}
	subject := g2Hash("subject-u1")
	for _, secret := range []string{g4CookieSwitchRace, g4CookieLogoutRace} {
		mustExec(t, db, `INSERT INTO browser_sessions (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash,
subject_class, policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_permission_features, issued_at,
last_seen_at, idle_expires_at, absolute_expires_at, created_at, updated_at)
VALUES ($1, $2, 't-active', 'w-1', $3, 'local_user', 'sha256:5eed0e1a', '["r-reader"]', true, false, '[]', $4, $4, $5, $6, $4, $4)`,
			g2Hash(secret), g2Hash("csrf-"+secret), subject, past, future, future.Add(24*time.Hour))
	}
	for _, id := range []string{g4TokenRevoke, g4TokenRotate, g4TokenRaceRotate, g4TokenRaceRevoke, g4TokenRaceBoth} {
		mustExec(t, db, `INSERT INTO identity_token_metadata (token_id, token_hash, token_class, tenant_id, workspace_id, user_id,
status, display_handle_hash, display_label, policy_revision_hash, issued_at, expires_at, created_at, updated_at)
VALUES ($1, $2, 'personal', 't-active', 'w-1', 'u-1', 'active', $3, $1, 'sha256:5eed0e1a', $4, $5, $4, $4)`,
			id, g2Hash("esk_"+id), g2Hash(id), past, future)
	}
}

// g4FixtureEnv is the dest environment: the G2 environment with
// AuthWrite pointed at the cohesive auth role (#889).
func g4FixtureEnv(t *testing.T, f *g4Fixture) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g4Dest boots one dest replica the production way and returns its
// handler, its library holder, and its pools.
func g4Dest(t *testing.T, core string, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g4 == nil {
		t.Fatal("dest boot did not mount the G4 library")
	}
	return srv.Handler(""), lib, pools
}

// g4Pair is one differential: the dest boot over fixture dest and the
// owner-backed reference mux over fixture ref.
type g4Pair struct {
	dest, ref   *g4Fixture
	destH, refH http.Handler
	lib         *libraryAuth
	pools       *authPools
}

// newG4Pair builds two identical fixtures and both sides.
func newG4Pair(t *testing.T, core string) *g4Pair {
	t.Helper()
	p := &g4Pair{dest: newG4Fixture(t), ref: newG4Fixture(t)}
	p.destH, p.lib, p.pools = g4Dest(t, core, g4FixtureEnv(t, p.dest))
	p.refH = g2Reference(t, p.ref.owner, g4FixtureEnv(t, p.ref))
	return p
}
