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

// Auth-G3 fixture harness (eshu-hq/eshu-api#557). The TestFixture_AuthG3*
// suites run only when ESHU_API_AUTH_G3_PG_DSN names a throwaway
// PostgreSQL whose user may create databases and roles; otherwise they
// skip. CI gives them their own service container in the auth-g3-fixtures
// job, which fails on any skip.
//
// Each suite builds the G2 fixture (pinned core DDL, the session and audit
// roles, the G2 seed) on that cluster, adds the admin_read login role with
// the census column grants below, and seeds a second active tenant whose
// every identifier carries the marker "xtn". The dest side is the
// production boot over authwrite pools on the three roles; the reference
// is the core-api-shaped mux over the database owner (g2Reference).

// authG3FixtureDSNEnv names the fixture cluster DSN.
const authG3FixtureDSNEnv = "ESHU_API_AUTH_G3_PG_DSN"

// authG3AdminReadRole is the census role name (iac
// scripts/auth_g3_admin_read_census.py ROLE). The fixture suffixes it per
// run, as the G2 fixture suffixes its roles, so reruns on one cluster and
// a crashed run's leftover never collide.
const authG3AdminReadRole = "eshu_api_authlib_admin_read"

// authG3AdminReadGrants is the admin_read role's grant set, ported column
// for column, in census order, from the SELECT map of the iac census
// scripts/auth_g3_admin_read_census.py (eshu-hq/eshu-api#555, the single
// source for these grants; docs/decisions/auth-g3-census.md). SELECT
// only: no sealed-secret, hash-of-credential, or key_id column. %s is the
// role. Any change here must diff against that census in the same change.
const authG3AdminReadGrants = `
GRANT SELECT (invite_id, role_id, status, expires_at, accepted_at, revoked_at, created_at, updated_at,
  tenant_id, workspace_id, tombstoned_at) ON identity_invitations TO %[1]s;
GRANT SELECT (user_id, role_id, assignment_source, status, effective_at, expires_at, tenant_id, workspace_id,
  tombstoned_at) ON identity_membership_roles TO %[1]s;
GRANT SELECT (role_id, status, built_in, tenant_id, tombstoned_at) ON identity_roles TO %[1]s;
GRANT SELECT (role_id, grant_id, action, feature, data_class, scope_class, status, tenant_id, tombstoned_at)
  ON identity_role_grants TO %[1]s;
GRANT SELECT (provider_config_id, provider_kind, status, tenant_id, tombstoned_at)
  ON identity_provider_configs TO %[1]s;
GRANT SELECT (provider_config_id, tenant_id, workspace_id, role_id, external_group_hash, status, effective_at,
  expires_at, tombstoned_at) ON identity_provider_group_role_mappings TO %[1]s;
GRANT SELECT (token_id, token_class, user_id, service_principal_id, status, display_label, issued_at,
  expires_at, revoked_at, tenant_id, workspace_id) ON identity_token_metadata TO %[1]s;
GRANT SELECT (require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds,
  absolute_timeout_seconds, sso_admin_verified_at, sso_admin_verified_provider_config_id,
  policy_revision_hash, updated_at, tenant_id) ON identity_sign_in_policies TO %[1]s;
GRANT SELECT (event_type, actor_class, actor_id_hash, service_principal_id, scope_class, scope_id_hash,
  decision, reason_code, correlation_id, policy_revision_hash, occurred_at, tenant_id, workspace_id, event_id)
  ON governance_audit_events TO %[1]s;
`

// authG3SecretColumns are the census SECRET_COLUMNS: columns the role must
// never hold, whatever a read references.
var authG3SecretColumns = map[string][]string{
	"identity_provider_config_revisions": {"sealed_secret", "credential_handle"},
	"identity_provider_configs":          {"credential_handle", "provider_key_hash"},
	"identity_token_metadata":            {"token_hash"},
	"identity_invitations":               {"invite_code_hash", "invitee_handle_hash", "inviter_subject_id_hash"},
	"identity_local_credentials":         {"password_hash", "password_parameters_hash"},
	"identity_mfa_factors":               {"secret_credential_handle", "public_key_hash"},
	"identity_bootstrap_credentials":     {"sealed_credential", "key_id"},
	"browser_sessions":                   {"session_hash", "csrf_token_hash"},
}

// G3 fixture credentials (test-only). The other tenant's admin cookie
// and every other-tenant identifier carry the marker authG3OtherMarker.
const (
	g3CookieOther     = "g3-cookie-xtn-admin"
	authG3OtherMarker = "xtn"
)

// g3Fixture is the G2 fixture plus the admin_read role and the cohesive
// auth role (#889): the single login the dest boot opens as AuthWrite,
// holding the G2 session grants plus the admin_read census, since the
// one AuthWrite pool serves both session resolution and the G3 admin
// reads. adminReadRole stays the pure census role (its least privilege
// is pinned by TestFixture_AuthG3NegativeGrants over a direct login).
type g3Fixture struct {
	*g2Fixture
	adminReadRole string
	adminReadDSN  string
	authRole      string
	authDSN       string
}

// newG3Fixture builds the G2 fixture on ESHU_API_AUTH_G3_PG_DSN, adds the
// admin_read role with the census grants, and seeds the G3 rows.
func newG3Fixture(t *testing.T) *g3Fixture {
	t.Helper()
	g2 := newG2FixtureOn(t, authG3FixtureDSNEnv)
	f := &g3Fixture{g2Fixture: g2, adminReadRole: authG3AdminReadRole + "_" + strings.TrimPrefix(g2.sessRole, "g2sess_")}
	mustExec(t, f.owner, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' NOSUPERUSER NOINHERIT", f.adminReadRole, g2FixturePassword))
	// Registered after the G2 cleanups, so it runs first, while the
	// scratch database and the owner handle still exist.
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+f.adminReadRole)
		_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+f.adminReadRole)
	})
	f.adminReadDSN = dsnWith(t, f.base, f.scratch, f.adminReadRole, g2FixturePassword)
	mustExec(t, f.owner, fmt.Sprintf(authG3AdminReadGrants, f.adminReadRole))
	// The cohesive AuthWrite login (#889): session resolution and the
	// G3 admin reads share one pool, so this role holds both grant sets.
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
	seedG3(t, f.owner)
	return f
}

// seedG3 adds the G3 rows: for t-active an invitation, a provider config
// with a group mapping, a sign-in policy, and audit events; and a second
// active tenant (t-xtn) with its own admin, role, cookie, token,
// invitation, provider, mapping, policy, and audit events.
func seedG3(t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	mustExec(t, db, `INSERT INTO tenants (tenant_id, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-xtn', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	mustExec(t, db, `INSERT INTO workspaces (tenant_id, workspace_id, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-xtn', 'w-1', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	subject := g2Hash("subject-u-xtn")
	mustExec(t, db, `INSERT INTO identity_users (user_id, subject_id_hash, status, created_at, updated_at)
VALUES ('u-xtn', $2, 'active', $1, $1)`, past, subject)
	mustExec(t, db, `INSERT INTO identity_tenant_memberships (tenant_id, workspace_id, user_id, status, membership_source,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-xtn', 'w-1', 'u-xtn', 'active', 'local', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_roles (tenant_id, role_id, role_key_hash, status, policy_revision_hash, created_at, updated_at)
VALUES ('t-xtn', 'r-xtn-admin', 'rk-xtn', 'active', 'sha256:5eed0e1a', $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_membership_roles (tenant_id, workspace_id, user_id, role_id, assignment_source, status,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-xtn', 'w-1', 'u-xtn', 'r-xtn-admin', 'local', 'active', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	mustExec(t, db, `INSERT INTO identity_role_grants (tenant_id, role_id, grant_id, action, feature, data_class, scope_class, status,
policy_revision_hash, effective_at, created_at, updated_at) VALUES ('t-xtn', 'r-xtn-admin', 'g-xtn', 'read', 'code', 'source', 'tenant', 'active', 'sha256:5eed0e1a', $1, $1, $1)`, past)
	mustExec(t, db, `INSERT INTO browser_sessions (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash,
subject_class, policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_permission_features, issued_at,
last_seen_at, idle_expires_at, absolute_expires_at, created_at, updated_at)
VALUES ($1, $2, 't-xtn', 'w-1', $3, 'local_user', 'sha256:5eed0e1a', '["r-xtn-admin"]', true, false, '[]', $4, $4, $5, $6, $4, $4)`,
		g2Hash(g3CookieOther), g2Hash("csrf-"+g3CookieOther), subject, past, future, future.Add(24*time.Hour))
	mustExec(t, db, `INSERT INTO identity_token_metadata (token_id, token_hash, token_class, tenant_id, workspace_id, user_id,
status, policy_revision_hash, issued_at, expires_at, created_at, updated_at)
VALUES ('tok-xtn', $2, 'personal', 't-xtn', 'w-1', 'u-xtn', 'active', 'sha256:5eed0e1a', $1, $3, $1, $1)`, past, g2Hash("esk_g3_xtn"), future)
	for _, tn := range []struct{ tenant, role, tag string }{{"t-active", "r-reader", "act"}, {"t-xtn", "r-xtn-admin", authG3OtherMarker}} {
		mustExec(t, db, `INSERT INTO identity_invitations (invite_id, tenant_id, workspace_id, invite_code_hash, invitee_handle_hash,
role_id, status, policy_revision_hash, expires_at, created_at, updated_at)
VALUES ($1, $2, 'w-1', $3, $4, $5, 'active', 'sha256:5eed0e1a', $6, $7, $7)`,
			"inv-"+tn.tag, tn.tenant, g2Hash("invite-code-"+tn.tag), g2Hash("invitee-"+tn.tag), tn.role, future, past)
		mustExec(t, db, `INSERT INTO identity_provider_configs (provider_config_id, tenant_id, provider_kind, provider_key_hash, status,
credential_handle, created_at, updated_at) VALUES ($1, $2, 'oidc', $3, 'active', $4, $5, $5)`,
			"pc-"+tn.tag, tn.tenant, "pkh-"+tn.tag, "credential-handle-"+tn.tag, past)
		mustExec(t, db, `INSERT INTO identity_provider_group_role_mappings (provider_config_id, external_group_hash, tenant_id, workspace_id,
role_id, status, mapping_source, policy_revision_hash, effective_at, created_at, updated_at)
VALUES ($1, $2, $3, 'w-1', $4, 'active', 'oidc', 'sha256:5eed0e1a', $5, $5, $5)`,
			"pc-"+tn.tag, g2Hash("group-"+tn.tag), tn.tenant, tn.role, past)
		mustExec(t, db, `INSERT INTO identity_sign_in_policies (tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users,
idle_timeout_seconds, absolute_timeout_seconds, policy_revision_hash, updated_at) VALUES ($1, false, true, $2, 3600, 86400, $3, $4)`,
			tn.tenant, tn.tag == authG3OtherMarker, "sha256:policy-"+tn.tag, past)
		for i, decision := range []string{"allowed", "denied"} {
			// A browser-session actor row must carry a core-shaped actor
			// hash, or core's validation fails the whole list.
			mustExec(t, db, `INSERT INTO governance_audit_events (event_id, event_type, actor_class, actor_id_hash, scope_class, decision,
reason_code, correlation_id, policy_revision_hash, occurred_at, persisted_at, tenant_id, workspace_id)
VALUES ($1, 'read_authorization', 'browser_session', $6, 'tenant', $2, 'seeded', $3, 'sha256:5eed0e1a', $4, $4, $5, 'w-1')`,
				fmt.Sprintf("ev-%s-%d", tn.tag, i), decision, "corr-"+tn.tag, past.Add(time.Duration(i)*time.Minute), tn.tenant,
				g2Hash("actor-"+tn.tag))
		}
	}
	mustExec(t, db, `INSERT INTO governance_audit_events (event_id, event_type, actor_class, scope_class, decision, reason_code,
occurred_at, persisted_at) VALUES ('ev-global', 'read_authorization', 'anonymous', 'tenant', 'denied', 'authentication_required', $1, $1)`, past)
}

// g3FixtureEnv is the shared environment both sides read: the G2
// environment with AuthWrite pointed at the cohesive auth role
// (session + admin_read grants, #889).
func g3FixtureEnv(t *testing.T, f *g3Fixture) map[string]string {
	t.Helper()
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	env[pgpools.AuthWriteDSNEnv] = f.authDSN
	return env
}

// g3Dest boots one dest replica the production way and returns its
// handler, its library holder, and its pools.
func g3Dest(t *testing.T, core string, env map[string]string) (http.Handler, *libraryAuth, *authPools) {
	t.Helper()
	restoreOtelGlobal(t)
	pools := openAuthPoolsForTest(t, env)
	srv := api.NewServer(g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g3 == nil {
		t.Fatal("dest boot did not mount the G3 library")
	}
	return srv.Handler(""), lib, pools
}
