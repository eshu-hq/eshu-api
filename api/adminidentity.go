// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// AdminIdentityMutations native routes: the five tenant-scoped admin
// identity mutation routes served locally through the G6a auth lane.
const (
	adminIdentityRevokeInvitationRoute = "POST /api/v0/auth/local/invitations/{invite_id}/revoke"
	adminIdentityGrantRoleRoute        = "POST /api/v0/auth/admin/role-assignments"
	adminIdentityRevokeRoleRoute       = "POST /api/v0/auth/admin/role-assignments/revoke"
	adminIdentityCreateMappingRoute    = "POST /api/v0/auth/admin/idp-group-mappings"
	adminIdentityDeleteMappingRoute    = "DELETE /api/v0/auth/admin/idp-group-mappings/{mapping_ref}"
)

// adminIdentityRoutes lists every route of the AdminIdentityMutations
// family in registration order.
var adminIdentityRoutes = []string{
	adminIdentityRevokeInvitationRoute,
	adminIdentityGrantRoleRoute,
	adminIdentityRevokeRoleRoute,
	adminIdentityCreateMappingRoute,
	adminIdentityDeleteMappingRoute,
}
