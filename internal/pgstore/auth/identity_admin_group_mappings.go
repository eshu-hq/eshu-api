// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// CreateAdminIdPGroupMapping idempotently activates a group->role mapping scoped
// strictly to the supplied tenant and workspace. It validates the provider
// config and role exist and are active in the tenant before creating; an unknown
// or tombstoned provider/role returns ProviderValid/RoleValid=false without
// writing. The external group is supplied only as its hash. A concurrent
// re-create converges on one row via the primary-key conflict target.
func (s *IdentitySubjectStore) CreateAdminIdPGroupMapping(
	ctx context.Context,
	create AdminIdPGroupMappingCreate,
) (AdminIdPGroupMappingCreateResult, error) {
	if s.database == nil {
		return AdminIdPGroupMappingCreateResult{}, errors.New("identity subject store database is required")
	}
	create.ProviderConfigID = strings.TrimSpace(create.ProviderConfigID)
	create.ExternalGroupHash = strings.TrimSpace(create.ExternalGroupHash)
	create.TenantID = strings.TrimSpace(create.TenantID)
	create.WorkspaceID = strings.TrimSpace(create.WorkspaceID)
	create.RoleID = strings.TrimSpace(create.RoleID)
	if create.ProviderConfigID == "" || create.ExternalGroupHash == "" || create.TenantID == "" || create.RoleID == "" {
		return AdminIdPGroupMappingCreateResult{}, errors.New("provider_config_id, external_group_hash, tenant_id, and role_id are required")
	}
	if create.MappingSource == "" {
		create.MappingSource = "admin"
	}

	providerActive, err := s.activeProviderExists(ctx, create.ProviderConfigID, create.TenantID)
	if err != nil {
		return AdminIdPGroupMappingCreateResult{}, err
	}
	if !providerActive {
		return AdminIdPGroupMappingCreateResult{ProviderValid: false}, nil
	}
	roleActive, err := s.activeRoleExists(ctx, create.TenantID, create.RoleID)
	if err != nil {
		return AdminIdPGroupMappingCreateResult{}, err
	}
	if !roleActive {
		return AdminIdPGroupMappingCreateResult{ProviderValid: true, RoleValid: false}, nil
	}

	var mappingRef, status string
	var inserted bool
	mappingRows, err := s.database.QueryContext(
		ctx,
		createAdminIdPGroupMappingQuery,
		create.ProviderConfigID,
		create.ExternalGroupHash,
		create.TenantID,
		create.WorkspaceID,
		create.RoleID,
		create.MappingSource,
		create.PolicyRevisionHash,
		create.EffectiveAt.UTC(),
	)
	if err != nil {
		return AdminIdPGroupMappingCreateResult{}, fmt.Errorf("create admin idp group mapping: %w", err)
	}
	if err := scanMappingRefStatusInserted(mappingRows, &mappingRef, &status, &inserted); err != nil {
		return AdminIdPGroupMappingCreateResult{}, fmt.Errorf("create admin idp group mapping: %w", err)
	}
	return AdminIdPGroupMappingCreateResult{
		ProviderValid: true,
		RoleValid:     true,
		Created:       inserted,
		MappingRef:    mappingRef,
		Status:        status,
	}, nil
}

// DeleteAdminIdPGroupMapping tombstones one active group->role mapping resolved
// by its opaque mapping_ref, scoped strictly to the supplied tenant and
// workspace. Idempotent: an already-deleted or absent mapping reports
// Found=false without error.
func (s *IdentitySubjectStore) DeleteAdminIdPGroupMapping(
	ctx context.Context,
	del AdminIdPGroupMappingDelete,
) (AdminIdPGroupMappingDeleteResult, error) {
	if s.database == nil {
		return AdminIdPGroupMappingDeleteResult{}, errors.New("identity subject store database is required")
	}
	del.MappingRef = strings.TrimSpace(del.MappingRef)
	del.TenantID = strings.TrimSpace(del.TenantID)
	del.WorkspaceID = strings.TrimSpace(del.WorkspaceID)
	if del.MappingRef == "" || del.TenantID == "" {
		return AdminIdPGroupMappingDeleteResult{}, errors.New("mapping_ref and tenant_id are required")
	}
	rows, err := s.database.QueryContext(
		ctx,
		deleteAdminIdPGroupMappingQuery,
		del.TenantID,
		del.WorkspaceID,
		del.RevokedAt.UTC(),
		del.MappingRef,
	)
	if err != nil {
		return AdminIdPGroupMappingDeleteResult{}, fmt.Errorf("delete admin idp group mapping: %w", err)
	}
	defer func() { _ = rows.Close() }()
	deleted := false
	for rows.Next() {
		var providerConfigID string
		if err := rows.Scan(&providerConfigID); err != nil {
			return AdminIdPGroupMappingDeleteResult{}, fmt.Errorf("scan admin idp group mapping delete: %w", err)
		}
		deleted = true
	}
	if err := rows.Err(); err != nil {
		return AdminIdPGroupMappingDeleteResult{}, fmt.Errorf("delete admin idp group mapping: %w", err)
	}
	return AdminIdPGroupMappingDeleteResult{Found: deleted, Deleted: deleted}, nil
}

// activeMembershipExists reports whether a user has an active, non-disabled,
// non-tombstoned tenant/workspace membership. identity_membership_roles has a
// FK to identity_tenant_memberships(tenant_id,workspace_id,user_id); this
// precheck converts a foreseeable FK violation into a UserValid=false 4xx
// instead of a server error.
func (s *IdentitySubjectStore) activeMembershipExists(ctx context.Context, tenantID, workspaceID, userID string) (bool, error) {
	rows, err := s.database.QueryContext(ctx, selectActiveMembershipExistsQuery, tenantID, workspaceID, userID)
	if err != nil {
		return false, fmt.Errorf("select active membership: %w", err)
	}
	defer func() { _ = rows.Close() }()
	exists := rows.Next()
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("select active membership: %w", err)
	}
	return exists, nil
}

// activeRoleExists reports whether a role is active and not tombstoned in the
// tenant.
func (s *IdentitySubjectStore) activeRoleExists(ctx context.Context, tenantID, roleID string) (bool, error) {
	rows, err := s.database.QueryContext(ctx, selectActiveRoleExistsQuery, tenantID, roleID)
	if err != nil {
		return false, fmt.Errorf("select active role: %w", err)
	}
	defer func() { _ = rows.Close() }()
	exists := rows.Next()
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("select active role: %w", err)
	}
	return exists, nil
}

// activeProviderExists reports whether a provider config is active and not
// tombstoned in the tenant.
func (s *IdentitySubjectStore) activeProviderExists(ctx context.Context, providerConfigID, tenantID string) (bool, error) {
	rows, err := s.database.QueryContext(ctx, selectActiveProviderExistsQuery, providerConfigID, tenantID)
	if err != nil {
		return false, fmt.Errorf("select active provider: %w", err)
	}
	defer func() { _ = rows.Close() }()
	exists := rows.Next()
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("select active provider: %w", err)
	}
	return exists, nil
}

// scanSingleInvitationStatus scans the optional single invitation-status row.
// All time columns are NULLABLE so they are scanned as sql.NullTime.
func scanSingleInvitationStatus(rows db.Rows, status *string, revokedAt, acceptedAt, expiresAt *sql.NullTime) (bool, error) {
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return false, rows.Err()
	}
	if err := rows.Scan(status, revokedAt, acceptedAt, expiresAt); err != nil {
		return false, err
	}
	return true, rows.Err()
}

// scanStatusInserted scans a single (status, inserted) row from a RETURNING upsert.
func scanStatusInserted(rows db.Rows, status *string, inserted *bool) error {
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return errors.New("upsert returned no row")
	}
	if err := rows.Scan(status, inserted); err != nil {
		return err
	}
	return rows.Err()
}

// scanMappingRefStatusInserted scans a single (mapping_ref, status, inserted) row.
func scanMappingRefStatusInserted(rows db.Rows, mappingRef, status *string, inserted *bool) error {
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return errors.New("upsert returned no row")
	}
	if err := rows.Scan(mappingRef, status, inserted); err != nil {
		return err
	}
	return rows.Err()
}
