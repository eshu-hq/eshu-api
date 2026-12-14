// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// authG5bIdentityWriteGrants is the identity_write role's grant set,
// ported column for column from the census of the deploy repo census
// script auth_g5b_identity_write_census.py (eshu-hq/eshu-api#578, the
// single source for these grants; docs/decisions/auth-g5b-census.md),
// grouped INSERT, UPDATE, then SELECT, tables in name order. Column level
// only, but for the ONE table-level DELETE on identity_local_auth_attempts
// (an admin password reset clears the lockout row). Never SELECT on
// identity_local_credentials.password_hash or password_parameters_hash,
// identity_mfa_factors.secret_credential_handle or public_key_hash, or
// identity_mfa_recovery_codes.recovery_code_hash; nothing on
// identity_token_metadata, the provider-config tables, or
// governance_audit_events. %[1]s is the role. Any change here must diff
// against that census in the same change.
//
// coreserve v0.9.22 widens the set, every line probed on PostgreSQL 18
// against the pinned SQL: local bootstrap now seeds the built-in
// authorization catalog (core seedBuiltInAuthorizationGrantQuery, an
// INSERT on every identity_role_grants column with ON CONFLICT
// (tenant_id, role_id, grant_id) DO NOTHING, whose arbiter needs SELECT
// on those three columns); setup step 2 renames the bootstrap owner
// (core renameLocalIdentityUserQuery and
// updateBootstrapCredentialSubjectQuery: UPDATE identity_users
// subject_id_hash and profile_handle_hash, UPDATE
// identity_bootstrap_credentials subject_id_hash and username_hash); and
// the setup seal reads and writes identity_bootstrap_credentials
// setup_completed_at (core migration 500; selectSetupNeededQuery,
// selectSetupClaimOpenQuery, completeSetupSealQuery,
// consumeSetupBootstrapCredentialDeferredQuery,
// completeSetupSealBySlotQuery, and the lock-held state reads).
const authG5bIdentityWriteGrants = `
GRANT INSERT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids, allowed_repository_ids,
  allowed_permission_features, allowed_permission_data_classes, external_provider_config_id, external_subject_id_hash,
  external_auth_validated_at, external_auth_stale_after, external_group_hashes, issued_at, last_seen_at,
  idle_expires_at, absolute_expires_at, revoked_at, created_at, updated_at) ON browser_sessions TO %[1]s;
GRANT INSERT (recovery_id, tenant_id, workspace_id, subject_id_hash, break_glass_code_hash, status, reason_code,
  policy_revision_hash, enabled_at, expires_at, disabled_at, used_at, created_at, updated_at) ON
  identity_break_glass_windows TO %[1]s;
GRANT INSERT (invite_id, tenant_id, workspace_id, invite_code_hash, invitee_handle_hash, inviter_subject_id_hash,
  role_id, status, policy_revision_hash, expires_at, accepted_by_user_id, accepted_at, revoked_at, tombstoned_at,
  created_at, updated_at) ON identity_invitations TO %[1]s;
GRANT INSERT (credential_id, user_id, password_hash, password_algorithm, password_parameters_hash, status, created_at,
  rotated_at, expires_at, revoked_at, must_change_password) ON identity_local_credentials TO %[1]s;
GRANT INSERT (tenant_id, workspace_id, user_id, role_id, assignment_source, status, policy_revision_hash,
  effective_at, expires_at, tombstoned_at, created_at, updated_at) ON identity_membership_roles TO %[1]s;
GRANT INSERT (tenant_id, role_id, grant_id, action, feature, data_class, scope_class, scope_id_hash,
  repository_id_hash, status, policy_revision_hash, effective_at, expires_at, tombstoned_at, created_at, updated_at)
  ON identity_role_grants TO %[1]s;
GRANT INSERT (factor_id, user_id, factor_kind, status, secret_credential_handle, public_key_hash, created_at,
  verified_at, last_used_at, revoked_at) ON identity_mfa_factors TO %[1]s;
GRANT INSERT (user_id, factor_id, recovery_code_hash, status, created_at, used_at, revoked_at) ON
  identity_mfa_recovery_codes TO %[1]s;
GRANT INSERT (tenant_id, role_id, role_key_hash, status, built_in, policy_revision_hash, created_at, updated_at,
  tombstoned_at) ON identity_roles TO %[1]s;
GRANT INSERT (tenant_id, workspace_id, user_id, status, membership_source, policy_revision_hash, effective_at,
  expires_at, disabled_at, tombstoned_at, created_at, updated_at) ON identity_tenant_memberships TO %[1]s;
GRANT INSERT (user_id, subject_id_hash, status, profile_handle_hash, created_at, updated_at, disabled_at,
  tombstoned_at) ON identity_users TO %[1]s;
GRANT INSERT (tenant_id, status, display_handle_hash, policy_revision_hash, created_at, updated_at, tombstoned_at) ON
  tenants TO %[1]s;
GRANT INSERT (tenant_id, workspace_id, status, display_handle_hash, policy_revision_hash, created_at, updated_at,
  tombstoned_at) ON workspaces TO %[1]s;
GRANT UPDATE (csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class, policy_revision_hash,
  role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids, allowed_repository_ids,
  allowed_permission_features, allowed_permission_data_classes, external_provider_config_id, external_subject_id_hash,
  external_auth_validated_at, external_auth_stale_after, external_group_hashes, issued_at, last_seen_at,
  idle_expires_at, absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT UPDATE (sealed_credential, consumed_at, setup_completed_at, subject_id_hash, username_hash) ON
  identity_bootstrap_credentials TO %[1]s;
GRANT UPDATE (break_glass_code_hash, status, reason_code, policy_revision_hash, enabled_at, expires_at, disabled_at,
  used_at, updated_at) ON identity_break_glass_windows TO %[1]s;
GRANT UPDATE (invite_code_hash, invitee_handle_hash, inviter_subject_id_hash, role_id, status, policy_revision_hash,
  expires_at, revoked_at, tombstoned_at, updated_at, accepted_by_user_id, accepted_at) ON identity_invitations TO
  %[1]s;
GRANT UPDATE (status, revoked_at) ON identity_local_credentials TO %[1]s;
GRANT UPDATE (assignment_source, status, policy_revision_hash, effective_at, tombstoned_at, updated_at) ON
  identity_membership_roles TO %[1]s;
GRANT UPDATE (status, revoked_at) ON identity_mfa_factors TO %[1]s;
GRANT UPDATE (status, revoked_at) ON identity_mfa_recovery_codes TO %[1]s;
GRANT UPDATE (status, built_in, policy_revision_hash, updated_at, tombstoned_at) ON identity_roles TO %[1]s;
GRANT UPDATE (status, membership_source, policy_revision_hash, effective_at, disabled_at, tombstoned_at, updated_at)
  ON identity_tenant_memberships TO %[1]s;
GRANT UPDATE (status, disabled_at, updated_at, subject_id_hash, profile_handle_hash) ON identity_users TO %[1]s;
GRANT UPDATE (status, display_handle_hash, policy_revision_hash, updated_at, tombstoned_at) ON tenants TO %[1]s;
GRANT UPDATE (status, display_handle_hash, policy_revision_hash, updated_at, tombstoned_at) ON workspaces TO %[1]s;
GRANT SELECT (session_hash, csrf_token_hash, tenant_id, workspace_id, subject_id_hash, subject_class,
  policy_revision_hash, role_ids, all_scopes, permission_catalog_enforced, allowed_scope_ids, allowed_repository_ids,
  allowed_permission_features, allowed_permission_data_classes, external_provider_config_id, external_subject_id_hash,
  external_auth_validated_at, external_auth_stale_after, external_group_hashes, issued_at, last_seen_at,
  idle_expires_at, absolute_expires_at, revoked_at, updated_at) ON browser_sessions TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, subject_id_hash, consumed_at, sealed_credential, key_id, setup_completed_at)
  ON identity_bootstrap_credentials TO %[1]s;
GRANT SELECT (recovery_id, break_glass_code_hash, status, reason_code, policy_revision_hash, enabled_at, expires_at,
  updated_at) ON identity_break_glass_windows TO %[1]s;
GRANT SELECT (invite_id, tenant_id, workspace_id, role_id, policy_revision_hash, invite_code_hash, status,
  accepted_at, revoked_at, tombstoned_at, expires_at, invitee_handle_hash, inviter_subject_id_hash, updated_at) ON
  identity_invitations TO %[1]s;
GRANT SELECT (user_id) ON identity_local_auth_attempts TO %[1]s;
GRANT SELECT (user_id, status, revoked_at) ON identity_local_credentials TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, role_id, assignment_source, policy_revision_hash, effective_at,
  updated_at) ON identity_membership_roles TO %[1]s;
GRANT SELECT (user_id, status, revoked_at) ON identity_mfa_factors TO %[1]s;
GRANT SELECT (user_id, status, revoked_at) ON identity_mfa_recovery_codes TO %[1]s;
GRANT SELECT (tenant_id, role_id, grant_id) ON identity_role_grants TO %[1]s;
GRANT SELECT (tenant_id, role_id, policy_revision_hash, updated_at) ON identity_roles TO %[1]s;
GRANT SELECT (tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds,
  absolute_timeout_seconds, sso_admin_verified_at, sso_admin_verified_provider_config_id, policy_revision_hash,
  updated_at) ON identity_sign_in_policies TO %[1]s;
GRANT SELECT (tenant_id, workspace_id, user_id, membership_source, policy_revision_hash, effective_at, updated_at) ON
  identity_tenant_memberships TO %[1]s;
GRANT SELECT (user_id, subject_id_hash, tombstoned_at) ON identity_users TO %[1]s;
GRANT SELECT (tenant_id, status, display_handle_hash, policy_revision_hash, updated_at, tombstoned_at) ON tenants TO
  %[1]s;
GRANT SELECT (tenant_id, workspace_id, status, display_handle_hash, policy_revision_hash, updated_at, tombstoned_at)
  ON workspaces TO %[1]s;
GRANT DELETE ON identity_local_auth_attempts TO %[1]s;
`

// authG5bCensusColumns is the census column privilege count: 156 INSERT,
// 89 UPDATE and 112 SELECT.
const authG5bCensusColumns = 357

// authG5bCensusGrantLines is the number of column GRANT statements in
// authG5bIdentityWriteGrants (13 INSERT, 13 UPDATE, 16 SELECT tables).
const authG5bCensusGrantLines = 42
