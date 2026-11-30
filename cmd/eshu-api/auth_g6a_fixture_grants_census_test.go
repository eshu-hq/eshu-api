// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// authG6aAdminWriteGrants is the admin_write role's grant set, derived
// column for column from the pinned library SQL
// (docs/decisions/auth-g6a-census.md is the single source; the deploy-repo
// role is derived from that census), grouped INSERT, UPDATE, then SELECT,
// tables in name order. Column level only, no table-level privilege, no
// DELETE. The SELECT (xmax) grants are required: RETURNING (xmax = 0) is
// denied under column-only grants without them. Never SELECT on a
// password, MFA, token, provider-credential, or sealed column, and nothing
// on governance_audit_events. %[1]s is the role. Any change here must diff
// against the census in the same change.
const authG6aAdminWriteGrants = `
GRANT INSERT (tenant_id, workspace_id, user_id, role_id, assignment_source, status, policy_revision_hash,
  effective_at, expires_at, tombstoned_at, created_at, updated_at) ON identity_membership_roles TO %[1]s;
GRANT INSERT (provider_config_id, external_group_hash, tenant_id, workspace_id, role_id, status, mapping_source,
  policy_revision_hash, effective_at, expires_at, tombstoned_at, created_at, updated_at) ON
  identity_provider_group_role_mappings TO %[1]s;
GRANT INSERT (tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds,
  absolute_timeout_seconds, policy_revision_hash, updated_at) ON identity_sign_in_policies TO %[1]s;
GRANT UPDATE (revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT UPDATE (status, revoked_at, updated_at) ON identity_invitations TO %[1]s;
GRANT UPDATE (status, assignment_source, policy_revision_hash, effective_at, expires_at, tombstoned_at, updated_at)
  ON identity_membership_roles TO %[1]s;
GRANT UPDATE (status, mapping_source, policy_revision_hash, effective_at, expires_at, tombstoned_at, updated_at) ON
  identity_provider_group_role_mappings TO %[1]s;
GRANT UPDATE (require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds,
  absolute_timeout_seconds, policy_revision_hash, updated_at) ON identity_sign_in_policies TO %[1]s;
GRANT SELECT (tenant_id, subject_class, revoked_at) ON browser_sessions TO %[1]s;
GRANT SELECT (invite_id, tenant_id, workspace_id, status, revoked_at, accepted_at, expires_at, tombstoned_at) ON
  identity_invitations TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, role_id, status, tombstoned_at, assignment_source,
  policy_revision_hash, effective_at, updated_at, xmax) ON identity_membership_roles TO %[1]s;
GRANT SELECT (provider_config_id, tenant_id, status, tombstoned_at) ON identity_provider_configs TO %[1]s;
GRANT SELECT (provider_config_id, external_group_hash, tenant_id, workspace_id, role_id, status, tombstoned_at,
  mapping_source, policy_revision_hash, effective_at, updated_at, xmax) ON identity_provider_group_role_mappings TO
  %[1]s;
GRANT SELECT (tenant_id, role_id, status, tombstoned_at) ON identity_roles TO %[1]s;
GRANT SELECT (tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds,
  absolute_timeout_seconds, sso_admin_verified_at, sso_admin_verified_provider_config_id, policy_revision_hash,
  updated_at) ON identity_sign_in_policies TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, status, tombstoned_at, disabled_at) ON identity_tenant_memberships
  TO %[1]s;
`

// authG6aCensusColumns is the census column privilege count: 33 INSERT,
// 26 UPDATE and 58 SELECT.
const authG6aCensusColumns = 117

// authG6aCensusGrantLines is the number of column GRANT statements in
// authG6aAdminWriteGrants (3 INSERT, 5 UPDATE, 8 SELECT tables).
const authG6aCensusGrantLines = 16
