// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authhttp

import (
	"github.com/eshu-hq/eshu-api/internal/query/admin/identity"
	providerconfig "github.com/eshu-hq/eshu-api/internal/query/admin/provider/config"
)

// Admin identity and provider-config type/error aliases re-exported for auth wiring.
type (
	AdminInvitationListItem           = identity.InvitationListItem
	AdminRoleAssignmentListItem       = identity.RoleAssignmentListItem
	AdminIdPGroupMappingListItem      = identity.IdPGroupMappingListItem
	AdminAuditQuery                   = identity.AuditQuery
	AdminIdentityReadStore            = identity.ReadStore
	AdminIdentityMutationStore        = identity.MutationStore
	AdminIdentityAdmission            = identity.AdminIdentityAdmission
	AdminInvitationRevokeRequest      = identity.InvitationRevokeRequest
	AdminInvitationRevokeResult       = identity.InvitationRevokeResult
	AdminRoleAssignmentGrantRequest   = identity.RoleAssignmentGrantRequest
	AdminRoleAssignmentMutationResult = identity.RoleAssignmentMutationResult
	AdminRoleAssignmentRevokeRequest  = identity.RoleAssignmentRevokeRequest
	AdminIdPGroupMappingCreateRequest = identity.IdPGroupMappingCreateRequest
	AdminIdPGroupMappingCreateResult  = identity.IdPGroupMappingCreateResult
	AdminIdPGroupMappingDeleteRequest = identity.IdPGroupMappingDeleteRequest
	AdminIdPGroupMappingDeleteResult  = identity.IdPGroupMappingDeleteResult

	AdminProviderConfigDetail               = providerconfig.Detail
	AdminProviderConfigRevisionItem         = providerconfig.RevisionItem
	AdminProviderConfigCreateRequest        = providerconfig.CreateRequest
	AdminProviderConfigUpdateRequest        = providerconfig.UpdateRequest
	AdminProviderConfigRevertRequest        = providerconfig.RevertRequest
	AdminProviderConfigWriteResult          = providerconfig.WriteResult
	AdminProviderConfigConnectionTestResult = providerconfig.ConnectionTestResult
	AdminProviderConfigMutationStore        = providerconfig.MutationStore
	AdminProviderConfigReadStore            = providerconfig.ReadStore
	ProviderConfigConnectionTester          = providerconfig.ConnectionTester
)

// Admin provider-config sentinel errors re-exported for auth wiring.
var (
	ErrAdminProviderConfigDuplicateKey         = providerconfig.ErrDuplicateKey
	ErrAdminProviderConfigKeyringUnavailable   = providerconfig.ErrKeyringUnavailable
	ErrAdminProviderConfigRevisionNotFound     = providerconfig.ErrRevisionNotFound
	ErrAdminProviderConfigKindMismatch         = providerconfig.ErrKindMismatch
	ErrAdminProviderConfigRevisionChanged      = providerconfig.ErrRevisionChanged
	ErrAdminProviderConfigManagedByEnvironment = providerconfig.ErrManagedByEnvironment
)
